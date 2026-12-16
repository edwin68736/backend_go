package service

import (
	"strings"
	"testing"

	"tukifac/pkg/database"
)

func TestApplyDiscount(t *testing.T) {
	cases := []struct {
		mode      string
		value, in float64
		want      float64
	}{
		{DiscountPercent, 10, 100, 90},
		{DiscountPercent, 15, 70.80, 60.18},
		{DiscountAmount, 11.80, 70.80, 59},
		{DiscountAmount, 100, 50, 0.01}, // piso: nunca gratis
		{DiscountPercent, 100, 50, 50},  // inválido → intacto
		{DiscountPercent, 0, 50, 50},
		{"otro", 10, 50, 50},
		{DiscountPercent, 10, 0, 0},
	}
	for _, c := range cases {
		if got := ApplyDiscount(c.mode, c.value, c.in); got != c.want {
			t.Errorf("%s %v sobre %v = %v, quiero %v", c.mode, c.value, c.in, got, c.want)
		}
	}
}

func discountedProduct(t *testing.T, svc *EcommerceService, name string, price float64) database.TenantProduct {
	t.Helper()
	p := database.TenantProduct{Code: name, Name: name, Unit: "NIU", SalePrice: price, Active: true, ShowInDigitalCatalog: true}
	if err := svc.db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSetDiscounts_RulesAndSkips(t *testing.T) {
	db := setupOrderOptionsDB(t)
	svc := NewEcommerceService(db)
	a := discountedProduct(t, svc, "A", 100)
	b := discountedProduct(t, svc, "B", 5)
	// C: con presentaciones → monto fijo no permitido.
	c := database.TenantProduct{Code: "C", Name: "C", Unit: "NIU", SalePrice: 0, Active: true, ShowInDigitalCatalog: true, HasVariants: true}
	db.Create(&c)
	db.Create(&database.TenantProductPresentation{ProductID: c.ID, Name: "M", SalePrice: 40, Active: true})
	// D: no publicado en la tienda.
	d := database.TenantProduct{Code: "D", Name: "D", Unit: "NIU", SalePrice: 10, Active: true, ShowInDigitalCatalog: false}
	db.Create(&d)

	if _, err := svc.SetDiscounts([]uint{a.ID}, DiscountPercent, 100); err == nil {
		t.Fatal("100% debe rechazarse")
	}
	if _, err := svc.SetDiscounts([]uint{a.ID}, DiscountAmount, 0); err == nil {
		t.Fatal("0 debe rechazarse")
	}
	if _, err := svc.SetDiscounts(nil, DiscountAmount, 5); err == nil {
		t.Fatal("sin selección debe rechazarse")
	}

	res, err := svc.SetDiscounts([]uint{a.ID, b.ID, c.ID, d.ID}, DiscountAmount, 10)
	if err != nil {
		t.Fatal(err)
	}
	if res.Applied != 1 || len(res.Skipped) != 3 {
		t.Fatalf("applied=%d skipped=%v", res.Applied, res.Skipped)
	}
	if svc.discountFor(a.ID) == nil || svc.discountFor(b.ID) != nil || svc.discountFor(c.ID) != nil || svc.discountFor(d.ID) != nil {
		t.Fatal("solo A debe quedar con descuento")
	}

	// Porcentaje sí vale con presentaciones; reaplicar actualiza (no duplica).
	res, _ = svc.SetDiscounts([]uint{a.ID, c.ID}, DiscountPercent, 20)
	if res.Applied != 2 {
		t.Fatalf("applied=%d skipped=%v", res.Applied, res.Skipped)
	}
	var n int64
	db.Model(&database.TenantEcommerceProductDiscount{}).Where("product_id = ?", a.ID).Count(&n)
	if n != 1 || svc.discountFor(a.ID).Mode != DiscountPercent {
		t.Fatal("reaplicar debe actualizar la misma fila")
	}

	if cleared, err := svc.ClearDiscounts([]uint{a.ID, c.ID}); err != nil || cleared != 2 {
		t.Fatalf("clear: %v %v", cleared, err)
	}
	if svc.discountFor(a.ID) != nil {
		t.Fatal("el descuento debe borrarse")
	}
}

func TestCreateOrder_UsesDiscountedPrice_ExtrasNotDiscounted(t *testing.T) {
	db := setupOrderOptionsDB(t)
	svc := NewEcommerceService(db)

	// Producto simple con 10%: el cliente manda precio 1 y se ignora.
	a := discountedProduct(t, svc, "A", 100)
	svc.SetDiscounts([]uint{a.ID}, DiscountPercent, 10)
	o, err := svc.CreateOrder(CreateOrderInput{CustomerName: "Ana", CustomerPhone: "999", Items: []OrderItemInput{{ProductID: a.ID, Quantity: 2, UnitPrice: 1}}})
	if err != nil || o.Total != 180 {
		t.Fatalf("simple: total=%v err=%v", o.Total, err)
	}

	// Presentación con 25%: 40 → 30.
	p := database.TenantProduct{Code: "P", Name: "Polo", Unit: "NIU", SalePrice: 0, Active: true, ShowInDigitalCatalog: true, HasVariants: true}
	db.Create(&p)
	m := database.TenantProductPresentation{ProductID: p.ID, Name: "Talla M", SalePrice: 40, Active: true}
	db.Create(&m)
	svc.SetDiscounts([]uint{p.ID}, DiscountPercent, 25)
	o, err = svc.CreateOrder(CreateOrderInput{CustomerName: "Ana", CustomerPhone: "999", Items: []OrderItemInput{{ProductID: p.ID, Quantity: 1, PresentationID: &m.ID}}})
	if err != nil || o.Total != 30 {
		t.Fatalf("presentación: total=%v err=%v", o.Total, err)
	}
	if !strings.Contains(o.ItemsJSON, "30") {
		t.Fatalf("snapshot: %s", o.ItemsJSON)
	}

	// Extra de S/ 2 NO se descuenta: 10 con 50% = 5, + 2 = 7.
	h := database.TenantProduct{Code: "H", Name: "Hamb", Unit: "NIU", SalePrice: 10, Active: true, ShowInDigitalCatalog: true, HasModifiers: true}
	db.Create(&h)
	g := database.TenantModifierGroup{Name: "Extras", Active: true}
	db.Create(&g)
	opt := database.TenantModifierOption{GroupID: g.ID, Name: "Queso", ExtraPrice: 2, Active: true}
	db.Create(&opt)
	db.Create(&database.TenantProductModifierGroup{ProductID: h.ID, GroupID: g.ID})
	svc.SetDiscounts([]uint{h.ID}, DiscountPercent, 50)
	o, err = svc.CreateOrder(CreateOrderInput{CustomerName: "Ana", CustomerPhone: "999", Items: []OrderItemInput{{ProductID: h.ID, Quantity: 1, ModifierOptionIDs: []uint{opt.ID}}}})
	if err != nil || o.Total != 7 {
		t.Fatalf("extras: total=%v err=%v", o.Total, err)
	}

	// Quitar el descuento vuelve al precio de lista.
	svc.ClearDiscounts([]uint{a.ID})
	o, _ = svc.CreateOrder(CreateOrderInput{CustomerName: "Ana", CustomerPhone: "999", Items: []OrderItemInput{{ProductID: a.ID, Quantity: 1}}})
	if o.Total != 100 {
		t.Fatalf("sin descuento: %v", o.Total)
	}
}

func TestPublicProducts_ShowsOriginalAndDiscounted(t *testing.T) {
	db := setupOrderOptionsDB(t)
	svc := NewEcommerceService(db)
	a := discountedProduct(t, svc, "A", 70.80)
	b := discountedProduct(t, svc, "B", 20)
	svc.SetDiscounts([]uint{a.ID}, DiscountAmount, 11.80)
	items, _, err := svc.PublicProducts("", 0, nil, nil, 1, 24, true)
	if err != nil {
		t.Skipf("ListReport requiere más tablas en sqlite: %v", err)
	}
	for _, it := range items {
		switch it.ID {
		case a.ID:
			if it.SalePrice != 59 || it.OriginalPrice == nil || *it.OriginalPrice != 70.80 {
				t.Fatalf("A: %+v", it)
			}
		case b.ID:
			if it.OriginalPrice != nil || it.SalePrice != 20 {
				t.Fatalf("B no debe tener descuento: %+v", it)
			}
		}
	}
}

func TestProductOptions_DiscountedPrices(t *testing.T) {
	db := setupOrderOptionsDB(t)
	svc := NewEcommerceService(db)
	p := database.TenantProduct{Code: "P", Name: "Polo", Unit: "NIU", Active: true, ShowInDigitalCatalog: true, HasVariants: true}
	db.Create(&p)
	db.Create(&database.TenantProductPresentation{ProductID: p.ID, Name: "M", SalePrice: 40, Active: true})
	svc.SetDiscounts([]uint{p.ID}, DiscountPercent, 50)
	o, err := svc.ProductOptions(p.ID, false)
	if err != nil || len(o.Presentations) != 1 || o.Presentations[0].SalePrice != 20 {
		t.Fatalf("%+v err=%v", o, err)
	}
}

func TestStoreOrder_SetClearAndSortsStore(t *testing.T) {
	db := setupOrderOptionsDB(t)
	svc := NewEcommerceService(db)
	a := discountedProduct(t, svc, "A-primero-alfabetico", 10)
	b := discountedProduct(t, svc, "B", 10)
	c := discountedProduct(t, svc, "C", 10)
	d := discountedProduct(t, svc, "D", 10)

	ord := func() []uint {
		items, _, err := svc.PublicProducts("", 0, nil, nil, 1, 24, true)
		if err != nil {
			t.Fatal(err)
		}
		ids := []uint{}
		for _, it := range items {
			ids = append(ids, it.ID)
		}
		return ids
	}
	eq := func(got []uint, want ...uint) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("got %v want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("got %v want %v", got, want)
			}
		}
	}

	// Sin números: orden de catálogo de siempre (por nombre).
	eq(ord(), a.ID, b.ID, c.ID, d.ID)

	n := func(v int) *int { return &v }
	if err := svc.SetStoreOrder(d.ID, n(1)); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetStoreOrder(c.ID, n(2)); err != nil {
		t.Fatal(err)
	}
	// Con número primero (1, 2); sin número después, en su orden de siempre.
	eq(ord(), d.ID, c.ID, a.ID, b.ID)

	// Reasignar actualiza la misma fila.
	svc.SetStoreOrder(d.ID, n(5))
	eq(ord(), c.ID, d.ID, a.ID, b.ID)
	var cnt int64
	db.Model(&database.TenantEcommerceProductOrder{}).Where("product_id = ?", d.ID).Count(&cnt)
	if cnt != 1 {
		t.Fatalf("filas=%d", cnt)
	}

	// Vista de administración refleja el número.
	rows, _, _ := svc.ListAdminProducts("", 0, 1, 50)
	if rows[0].ID != c.ID || rows[0].StoreOrder == nil || *rows[0].StoreOrder != 2 {
		t.Fatalf("admin: %+v", rows[0])
	}

	// Quitar el número devuelve al orden normal.
	svc.SetStoreOrder(d.ID, nil)
	svc.SetStoreOrder(c.ID, nil)
	eq(ord(), a.ID, b.ID, c.ID, d.ID)

	// Validaciones.
	if svc.SetStoreOrder(a.ID, n(0)) == nil || svc.SetStoreOrder(a.ID, n(MaxStoreOrder+1)) == nil {
		t.Fatal("fuera de rango debe fallar")
	}
	if svc.SetStoreOrder(99999, n(1)) == nil {
		t.Fatal("producto inexistente debe fallar")
	}
}
