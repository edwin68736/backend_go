package service

import (
	"errors"
	"strings"
	"testing"
	"time"

	invsvc "tukifac/internal/inventory/service"
	"tukifac/internal/stockavailability"
	"tukifac/pkg/database"

	"gorm.io/gorm"
)

func tracked(t *testing.T, db *gorm.DB, code, name string, stock float64) database.TenantProduct {
	t.Helper()
	p := database.TenantProduct{Code: code, Name: name, Type: "product", Unit: "NIU", SalePrice: 10, IgvAffectationType: "10",
		PriceIncludesIgv: true, IsRestaurant: true, BranchID: 1, Active: true, ManageStock: true}
	if err := db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.TenantProductStock{ProductID: p.ID, BranchID: 1, Quantity: stock}).Error; err != nil {
		t.Fatal(err)
	}
	return p
}

func secondTable(t *testing.T, db *gorm.DB, first *database.TenantRestaurantTable) *database.TenantRestaurantTable {
	t.Helper()
	other := database.TenantRestaurantTable{BranchID: 1, FloorID: first.FloorID, Name: "Mesa 9", Capacity: 4, Status: "libre", Active: true}
	if err := db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	return &other
}

func line(p database.TenantProduct, qty float64) []NewOrderItem {
	id := p.ID
	return []NewOrderItem{{ProductID: &id, Quantity: qty, UnitPrice: 10}}
}

func TestAvailability_loPedidoEnOtraMesaRetieneElStockYAnularLoLibera(t *testing.T) {
	db, table := setupComboOrderTestDB(t)
	svc := New(db)
	p := tracked(t, db, "CERV", "Cerveza", 3)
	one, err := svc.OpenTableExtended(openInput(table.ID))
	if err != nil {
		t.Fatal(err)
	}
	two, err := svc.OpenTableExtended(openInput(secondTable(t, db, table).ID))
	if err != nil {
		t.Fatal(err)
	}
	order, err := svc.AddOrder(one.ID, nil, 1, line(p, 2), "")
	if err != nil {
		t.Fatal(err)
	}

	_, err = svc.AddOrder(two.ID, nil, 1, line(p, 2), "")
	if !errors.Is(err, invsvc.ErrInsufficientStock) {
		t.Fatalf("quedaba 1 libre y se pidieron 2: %v", err)
	}
	if !strings.Contains(err.Error(), "disponible 1") || !strings.Contains(err.Error(), "sin cobrar en") {
		t.Errorf("el mensaje debe decir lo libre y quién tiene el resto: %q", err)
	}

	menu, err := svc.MenuAvailability(1, []uint{p.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(menu) != 1 || !menu[0].Sellable || menu[0].Available == nil || *menu[0].Available != 1 || menu[0].Committed != 2 {
		t.Fatalf("carta: %+v", menu)
	}
	if _, err := svc.AddOrder(two.ID, nil, 1, line(p, 1), ""); err != nil {
		t.Fatalf("la unidad libre sí se puede pedir: %v", err)
	}
	menu, _ = svc.MenuAvailability(1, []uint{p.ID})
	if menu[0].Sellable || *menu[0].Available != 0 {
		t.Fatalf("debe verse agotado: %+v", menu[0])
	}

	// Para cobrar, lo ya pedido alcanza (2 + 1 contra 3 reales): no se bloquea por las reservas de otras mesas.
	shortages, err := svc.CheckCart(1, one.ID, nil, true)
	if err != nil || len(shortages) != 0 {
		t.Fatalf("cobro de la mesa: %+v %v", shortages, err)
	}

	if err := svc.CancelComanda(order.Comandas[0].ID, "se fueron", 1); err != nil {
		t.Fatal(err)
	}
	menu, _ = svc.MenuAvailability(1, []uint{p.ID})
	if *menu[0].Available != 2 {
		t.Fatalf("anular debe liberar: %+v", menu[0])
	}
}

func TestAvailability_lineasRepetidasSeSuman(t *testing.T) {
	db, table := setupComboOrderTestDB(t)
	svc := New(db)
	p := tracked(t, db, "CERV", "Cerveza", 3)
	sess, _ := svc.OpenTableExtended(openInput(table.ID))
	items := append(line(p, 2), line(p, 2)...)
	items[1].Notes = "bien fría"
	if _, err := svc.AddOrder(sess.ID, nil, 1, items, ""); !errors.Is(err, invsvc.ErrInsufficientStock) {
		t.Fatalf("2 + 2 con 3 en stock: %v", err)
	}
	shortages, err := svc.CheckCart(1, sess.ID, items, false)
	if err != nil || len(shortages) != 1 || len(shortages[0].Lines) != 2 || shortages[0].Available != 3 {
		t.Fatalf("revisión del carrito: %+v %v", shortages, err)
	}
}

func TestAvailability_comboValidaSusComponentes(t *testing.T) {
	db, table := setupComboOrderTestDB(t)
	f := seedComboFamiliar(t, db)
	svc := New(db)
	// El agua controla stock y está agotada; la gaseosa no.
	db.Model(&database.TenantProduct{}).Where("id = ?", f.Agua.ID).Update("manage_stock", true)
	db.Create(&database.TenantProductStock{ProductID: f.Agua.ID, BranchID: 1, Quantity: 0})
	sess, _ := svc.OpenTableExtended(openInput(table.ID))
	comboID := f.Combo.ID
	order := func(drink uint) error {
		_, err := svc.AddOrder(sess.ID, nil, 1, []NewOrderItem{{ProductID: &comboID, Quantity: 1,
			ComboJSON: comboSelectionJSON(t, f.BebidaG.ID, drink, 1)}}, "")
		return err
	}
	if err := order(f.Agua.ID); !errors.Is(err, invsvc.ErrInsufficientStock) || !strings.Contains(err.Error(), "Agua mineral") {
		t.Fatalf("combo con agua agotada: %v", err)
	}
	var n int64
	db.Model(&database.TenantComanda{}).Count(&n)
	if n != 0 {
		t.Fatalf("un combo rechazado no debe dejar comandas: %d", n)
	}
	menu, err := svc.MenuAvailability(1, []uint{comboID, f.Agua.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range menu {
		if m.ProductID == comboID && !m.Sellable {
			t.Errorf("el combo se puede armar con gaseosa: %+v", m)
		}
		if m.ProductID == f.Agua.ID && m.Sellable {
			t.Errorf("el agua está agotada: %+v", m)
		}
	}
	if err := order(f.Gaseosa.ID); err != nil {
		t.Fatalf("combo con gaseosa: %v", err)
	}
	// El componente fijo (pollo) agotado deja el combo sin poder armarse.
	db.Model(&database.TenantProduct{}).Where("id = ?", f.Pollo.ID).Update("manage_stock", true)
	menu, _ = svc.MenuAvailability(1, []uint{comboID})
	if menu[0].Sellable {
		t.Fatalf("sin pollo no hay combo: %+v", menu[0])
	}
}

// Un pedido olvidado no debe dejar sin vender lo que sí hay: solo reservan las comandas de las últimas 12 horas.
func TestAvailability_soloReservanLasComandasRecientes(t *testing.T) {
	db, table := setupComboOrderTestDB(t)
	svc := New(db)
	p := tracked(t, db, "CERV", "Cerveza", 3)
	one, _ := svc.OpenTableExtended(openInput(table.ID))
	two, _ := svc.OpenTableExtended(openInput(secondTable(t, db, table).ID))
	if _, err := svc.AddOrder(one.ID, nil, 1, line(p, 3), ""); err != nil {
		t.Fatal(err)
	}
	available := func() float64 {
		menu, err := svc.MenuAvailability(1, []uint{p.ID})
		if err != nil || len(menu) != 1 || menu[0].Available == nil {
			t.Fatalf("carta: %+v %v", menu, err)
		}
		return *menu[0].Available
	}
	if got := available(); got != 0 {
		t.Fatalf("comanda de hace un momento: debe reservar las 3, queda %v", got)
	}
	// Se olvidó: 13 horas sin cobrar ni anular.
	db.Model(&database.TenantComanda{}).Where("session_id = ?", one.ID).Update("created_at", time.Now().Add(-13*time.Hour))
	if got := available(); got != 3 {
		t.Fatalf("comanda de 13 h: ya no reserva, queda %v", got)
	}
	if _, err := svc.AddOrder(two.ID, nil, 1, line(p, 3), ""); err != nil {
		t.Fatalf("otra mesa puede pedir lo que solo retenía un pedido olvidado: %v", err)
	}
	// Una de 11 horas todavía reserva.
	db.Model(&database.TenantComanda{}).Where("session_id = ?", one.ID).Update("created_at", time.Now().Add(-11*time.Hour))
	db.Model(&database.TenantComanda{}).Where("session_id = ?", two.ID).Update("created_at", time.Now().Add(-13*time.Hour))
	if got := available(); got != 0 {
		t.Fatalf("comanda de 11 h: sigue reservando, queda %v", got)
	}
	// El cobro compara con el saldo real: lo ya pedido en la mesa se puede cobrar aunque la reserva haya vencido.
	shortages, err := svc.CheckCart(1, two.ID, nil, true)
	if err != nil || len(shortages) != 0 {
		t.Fatalf("cobro: %+v %v", shortages, err)
	}
}

func TestAvailability_interruptorApagaLasReservas(t *testing.T) {
	db, table := setupComboOrderTestDB(t)
	svc := New(db)
	p := tracked(t, db, "CERV", "Cerveza", 3)
	one, _ := svc.OpenTableExtended(openInput(table.ID))
	if _, err := svc.AddOrder(one.ID, nil, 1, line(p, 3), ""); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STOCK_RESERVATIONS", "off")
	menu, err := svc.MenuAvailability(1, []uint{p.ID})
	if err != nil || *menu[0].Available != 3 || menu[0].Committed != 0 {
		t.Fatalf("con el interruptor apagado se ve el saldo real: %+v %v", menu, err)
	}
	t.Setenv("STOCK_RESERVATIONS", "")
	if menu, _ = svc.MenuAvailability(1, []uint{p.ID}); *menu[0].Available != 0 {
		t.Fatalf("encendido otra vez: %+v", menu)
	}
}

func TestShortageMessage_nombraHasta5PedidosYDiceDondeAnular(t *testing.T) {
	sh := stockavailability.Shortage{Name: "SOTTEOK", Required: 1, OnHand: 25, Committed: 47, Available: 0,
		HeldBy: []string{"P-1", "P-2", "P-3", "P-4", "P-5", "P-6", "P-7"}}
	msg := sh.Message()
	for _, want := range []string{"pides 1", "disponible 0", "P-1, P-2, P-3, P-4, P-5 y 2 más", "anúlalas en Pedidos"} {
		if !strings.Contains(msg, want) {
			t.Errorf("el mensaje %q debe contener %q", msg, want)
		}
	}
	if strings.Contains(msg, "P-6") {
		t.Errorf("no debe nombrar más de 5: %q", msg)
	}
}
