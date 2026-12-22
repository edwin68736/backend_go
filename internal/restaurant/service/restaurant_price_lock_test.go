package service

import (
	"testing"

	"tukifac/pkg/database"
	"tukifac/pkg/tax"
)

// Sin el permiso o.pr (LockPrice) el precio de un producto del catálogo sale del catálogo aunque el
// cliente mande otro; con el permiso se conserva el precio acordado (comportamiento de siempre).
func TestResolveRestaurantOrderItem_LockPrice(t *testing.T) {
	db, f := setupDirectCheckoutDB(t)
	polloID := f.Pollo.ID // catálogo: 20

	locked := NewOrderItem{ProductID: &polloID, Quantity: 1, UnitPrice: 5, LockPrice: true}
	if _, err := resolveRestaurantOrderItem(db, &locked); err != nil {
		t.Fatal(err)
	}
	if locked.UnitPrice != 20 {
		t.Errorf("sin permiso: precio = %.2f, want 20 (catálogo)", locked.UnitPrice)
	}

	allowed := NewOrderItem{ProductID: &polloID, Quantity: 1, UnitPrice: 5}
	if _, err := resolveRestaurantOrderItem(db, &allowed); err != nil {
		t.Fatal(err)
	}
	if allowed.UnitPrice != 5 {
		t.Errorf("con permiso: precio = %.2f, want 5 (acordado)", allowed.UnitPrice)
	}
}

// El producto manual (sin product_id) nunca se bloquea: su precio lo pone siempre quien vende.
func TestResolveRestaurantOrderItem_LockPrice_ManualNoAfectado(t *testing.T) {
	db, _ := setupDirectCheckoutDB(t)
	manual := NewOrderItem{ProductName: "Servicio extra", Quantity: 1, UnitPrice: 7.5, LockPrice: true}
	if _, err := resolveRestaurantOrderItem(db, &manual); err != nil {
		t.Fatal(err)
	}
	if manual.UnitPrice != 7.5 {
		t.Errorf("manual: precio = %.2f, want 7.5", manual.UnitPrice)
	}
}

// Un producto sin precio configurado no se podría vender: ahí se respeta el precio escrito aunque esté bloqueado.
func TestResolveRestaurantOrderItem_LockPrice_ProductoSinPrecio(t *testing.T) {
	db, f := setupDirectCheckoutDB(t)
	if err := db.Model(&database.TenantProduct{}).Where("id = ?", f.Agua.ID).Update("sale_price", 0).Error; err != nil {
		t.Fatal(err)
	}
	aguaID := f.Agua.ID
	it := NewOrderItem{ProductID: &aguaID, Quantity: 1, UnitPrice: 3, LockPrice: true}
	if _, err := resolveRestaurantOrderItem(db, &it); err != nil {
		t.Fatal(err)
	}
	if it.UnitPrice != 3 {
		t.Errorf("sin precio de catálogo: precio = %.2f, want 3", it.UnitPrice)
	}
}

// Orden de aplicación en el cobro directo (payload final): con el candado el comprobante sale al precio de
// catálogo; sin candado, al acordado.
func TestCheckoutDirect_LockPrice_PrecioFinalEnLaVenta(t *testing.T) {
	for _, tc := range []struct {
		name string
		lock bool
		want float64
	}{{"sin permiso: catálogo", true, 20}, {"con permiso: acordado", false, 18}} {
		t.Run(tc.name, func(t *testing.T) {
			db, f := setupDirectCheckoutDB(t)
			if err := db.AutoMigrate(&database.TenantSale{}, &database.TenantSaleItem{}); err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&database.TenantCompanyConfig{SunatEnabled: true}).Error; err != nil {
				t.Fatal(err)
			}
			series := database.TenantDocumentSeries{BranchID: 1, DocType: "Boleta", SunatCode: "03", Series: "B001", Correlative: 1, Active: true}
			if err := db.Create(&series).Error; err != nil {
				t.Fatal(err)
			}
			polloID := f.Pollo.ID
			in := POSCheckoutInput{
				BranchID: 1, UserID: 1, OrderType: OrderTypeQuickSale, SeriesID: series.ID, DocType: "03",
				Items:    []NewOrderItem{{ProductID: &polloID, Quantity: 1, UnitPrice: 18, LockPrice: tc.lock}},
				Payments: []PaymentInput{{Method: "cash", Amount: tc.want}},
			}
			sale, err := NewRestaurantPOSCheckoutService(db).Checkout(in, tax.DefaultConfig())
			if err != nil {
				t.Fatalf("Checkout: %v", err)
			}
			if sale.Total != tc.want {
				t.Errorf("total = %.2f, want %.2f", sale.Total, tc.want)
			}
		})
	}
}

// Combo: sin permiso no se acepta un precio distinto del combo.
func TestResolveRestaurantOrderItem_LockPrice_Combo(t *testing.T) {
	db, f := setupDirectCheckoutDB(t)
	comboID := f.Combo.ID
	sel := comboSelectionJSON(t, f.BebidaG.ID, f.Agua.ID, 1)
	it := NewOrderItem{ProductID: &comboID, Quantity: 1, UnitPrice: 1, ComboJSON: sel, LockPrice: true}
	p, err := resolveRestaurantOrderItem(db, &it)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolveComboOrderItem(db, &it, p); err != nil {
		t.Fatal(err)
	}
	if it.UnitPrice <= 1 {
		t.Errorf("combo sin permiso: precio = %.2f, debía ser el del combo", it.UnitPrice)
	}
}
