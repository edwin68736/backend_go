package service

// Disponibilidad con MariaDB: carreras reales, venta de mostrador contra comandas, recetas en «bloquear» y cobro compuesto fallido.
// Necesita TUKIFAC_TEST_MYSQL_DSN (BD desechable cuyo nombre contenga "test"); sin ella se omite.

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	invsvc "tukifac/internal/inventory/service"
	recipesvc "tukifac/internal/recipes/service"
	salesvc "tukifac/internal/sales/service"
	"tukifac/pkg/database"
	"tukifac/pkg/database/tenantmigrations"
	"tukifac/pkg/tax"

	"gorm.io/gorm"
)

func availabilitySeries(t *testing.T, db *gorm.DB) database.TenantDocumentSeries {
	t.Helper()
	s := database.TenantDocumentSeries{BranchID: 1, DocType: "Boleta", SunatCode: "03", Series: "B001", Correlative: 1, Active: true}
	if err := db.Create(&s).Error; err != nil {
		t.Fatal(err)
	}
	return s
}

func stockOf(db *gorm.DB, productID uint) float64 {
	var row database.TenantProductStock
	db.Where("product_id = ? AND branch_id = 1", productID).First(&row)
	return row.Quantity
}

func counterSale(db *gorm.DB, seriesID uint, p database.TenantProduct, qty float64) error {
	id := p.ID
	_, err := salesvc.NewSaleService(db).Create(salesvc.CreateSaleInput{
		BranchID: 1, UserID: 1, SeriesID: seriesID, DocType: "03", IssueDate: time.Now(), TaxConfig: tax.DefaultConfig(),
		Items: []salesvc.SaleItemInput{{ProductID: &id, Code: p.Code, Description: p.Name, Unit: "NIU", Quantity: qty, UnitPrice: 10,
			IgvAffectationType: "10", PriceIncludesIgv: true, PriceAuthorized: true}},
		Payments: []salesvc.PaymentInput{{Method: "cash", Amount: 10 * qty}},
	})
	return err
}

func TestAvailability_dosMozosPidenLaUltimaUnidad(t *testing.T) {
	db := billConcurrencyDB(t)
	svc := New(db)
	for round := 0; round < 8; round++ {
		p := tracked(t, db, "ULT"+string(rune('A'+round)), "Última "+string(rune('A'+round)), 1)
		sessions := []uint{billTableWith(t, db, svc, round*2, nil), billTableWith(t, db, svc, round*2+1, nil)}
		errs := make([]error, 2)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range sessions {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				_, errs[i] = New(db).AddOrder(sessions[i], nil, 1, line(p, 1), "")
			}(i)
		}
		close(start)
		wg.Wait()
		ok := 0
		for _, err := range errs {
			switch {
			case err == nil:
				ok++
			case !errors.Is(err, invsvc.ErrInsufficientStock):
				t.Fatalf("ronda %d: error inesperado: %v", round, err)
			}
		}
		if ok != 1 {
			t.Fatalf("ronda %d: la última unidad la deben pedir exactamente uno, fueron %d (%v)", round, ok, errs)
		}
	}
}

func TestAvailability_mostradorYMozoCompitenPorLaUltimaUnidad(t *testing.T) {
	db := billConcurrencyDB(t)
	series := availabilitySeries(t, db)
	svc := New(db)
	// Hay al menos un pedido abierto en la sucursal, como en un salón en funcionamiento.
	other := tracked(t, db, "OTRO", "Otro", 100)
	if _, err := svc.AddOrder(billTableWith(t, db, svc, 99, nil), nil, 1, line(other, 1), ""); err != nil {
		t.Fatal(err)
	}
	for round := 0; round < 8; round++ {
		p := tracked(t, db, "ULT"+string(rune('A'+round)), "Última "+string(rune('A'+round)), 1)
		session := billTableWith(t, db, svc, round, nil)
		var orderErr, saleErr error
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); <-start; _, orderErr = New(db).AddOrder(session, nil, 1, line(p, 1), "") }()
		go func() { defer wg.Done(); <-start; saleErr = counterSale(db, series.ID, p, 1) }()
		close(start)
		wg.Wait()
		for _, err := range []error{orderErr, saleErr} {
			if err != nil && !errors.Is(err, invsvc.ErrInsufficientStock) {
				t.Fatalf("ronda %d: error inesperado: %v", round, err)
			}
		}
		if (orderErr == nil) == (saleErr == nil) {
			t.Fatalf("ronda %d: debe ganar exactamente uno (comanda=%v venta=%v, saldo %v)", round, orderErr, saleErr, stockOf(db, p.ID))
		}
	}
}

func TestAvailability_laVentaRespetaLoComandado(t *testing.T) {
	db := billConcurrencyDB(t)
	series := availabilitySeries(t, db)
	svc := New(db)
	p := tracked(t, db, "CERV", "Cerveza", 3)
	if _, err := svc.AddOrder(billTableWith(t, db, svc, 1, nil), nil, 1, line(p, 2), ""); err != nil {
		t.Fatal(err)
	}
	if err := counterSale(db, series.ID, p, 2); !errors.Is(err, invsvc.ErrInsufficientStock) || !strings.Contains(err.Error(), "M1") {
		t.Fatalf("dos están en la mesa M1: %v", err)
	}
	if err := counterSale(db, series.ID, p, 1); err != nil {
		t.Fatalf("la libre sí se vende: %v", err)
	}
	if got := stockOf(db, p.ID); got != 2 {
		t.Fatalf("saldo %v, quería 2", got)
	}
}

func TestAvailability_paraLlevarQueNoSeCobraNoDejaPedidoColgado(t *testing.T) {
	db := billConcurrencyDB(t)
	series := availabilitySeries(t, db)
	p := tracked(t, db, "CERV", "Cerveza", 5)
	// El cobro falla (los pagos no cubren) después de haber creado la sesión y las comandas.
	_, err := NewRestaurantPOSCheckoutService(db).Checkout(POSCheckoutInput{
		BranchID: 1, UserID: 1, OrderType: OrderTypeTakeaway, Items: line(p, 2), SeriesID: series.ID, DocType: "03",
		IssueDate: time.Now(), Payments: []PaymentInput{{Method: "cash", Amount: 1}},
	}, tax.DefaultConfig())
	if err == nil {
		t.Fatal("esperaba que el cobro fallara")
	}
	var sessions, comandas int64
	db.Model(&database.TenantTableSession{}).Count(&sessions)
	db.Model(&database.TenantComanda{}).Count(&comandas)
	if sessions != 0 || comandas != 0 {
		t.Fatalf("quedaron %d sesiones y %d comandas", sessions, comandas)
	}
}

func TestAvailability_cobroDiceTodosLosFaltantes(t *testing.T) {
	db := billConcurrencyDB(t)
	series := availabilitySeries(t, db)
	svc := New(db)
	a, b := tracked(t, db, "A", "Alfa", 5), tracked(t, db, "B", "Beta", 5)
	session := billTableWith(t, db, svc, 1, nil)
	if _, err := svc.AddOrder(session, nil, 1, append(line(a, 2), line(b, 2)...), ""); err != nil {
		t.Fatal(err)
	}
	db.Model(&database.TenantProductStock{}).Where("product_id IN ?", []uint{a.ID, b.ID}).Update("quantity", 0) // ajuste posterior
	_, err := svc.BillTable(BillInput{SessionID: session, UserID: 1, SeriesID: series.ID, DocType: "03", IssueDate: time.Now(),
		CloseSession: true, Payments: []PaymentInput{{Method: "cash", Amount: 40}}}, tax.DefaultConfig())
	if !errors.Is(err, invsvc.ErrInsufficientStock) || !strings.Contains(err.Error(), "Alfa") || !strings.Contains(err.Error(), "Beta") {
		t.Fatalf("debe nombrar los dos: %v", err)
	}
}

func TestAvailability_recetaEnBloquearLimitaAlComandar(t *testing.T) {
	db := billConcurrencyDB(t)
	for _, up := range []func(*gorm.DB) error{
		(tenantmigrations.V195Supplies{}).Up, (tenantmigrations.V198Recipes{}).Up, (tenantmigrations.V199RecipeConsumption{}).Up,
	} {
		if err := up(db); err != nil {
			t.Fatal(err)
		}
	}
	if err := database.SetRecipesEnabled(db, true); err != nil {
		t.Fatal(err)
	}
	if err := recipesvc.SaveConsumptionSettings(db, recipesvc.ConsumptionSettings{Consume: true, StockPolicy: recipesvc.PolicyBlock}); err != nil {
		t.Fatal(err)
	}
	svc := New(db)
	rice := tracked(t, db, "ARROZ", "Arroz", 1) // 1 kg
	dishes := make([]database.TenantProduct, 2)
	for i, name := range []string{"Chaufa", "Tacu tacu"} {
		dishes[i] = database.TenantProduct{Code: name, Name: name, Type: "product", Unit: "NIU", SalePrice: 10, IgvAffectationType: "10",
			PriceIncludesIgv: true, IsRestaurant: true, BranchID: 1, Active: true}
		if err := db.Create(&dishes[i]).Error; err != nil {
			t.Fatal(err)
		}
		recipe := database.TenantRecipe{ProductID: dishes[i].ID, YieldQty: 1, Version: 1}
		if err := db.Create(&recipe).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&database.TenantRecipeLine{RecipeID: recipe.ID, ComponentProductID: rice.ID, QtyNet: 0.4}).Error; err != nil {
			t.Fatal(err)
		}
	}
	menu, err := svc.MenuAvailability(1, []uint{dishes[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	if menu[0].Source != "recipe" || menu[0].Available == nil || *menu[0].Available != 2 || menu[0].Limiting != "Arroz" {
		t.Fatalf("porciones: %+v", menu[0])
	}
	session := billTableWith(t, db, svc, 1, nil)
	// Dos platos distintos comparten el arroz: 2 + 1 porciones no alcanzan.
	items := append(line(dishes[0], 2), line(dishes[1], 1)...)
	if _, err := svc.AddOrder(session, nil, 1, items, ""); !errors.Is(err, invsvc.ErrInsufficientStock) || !strings.Contains(err.Error(), "Arroz") {
		t.Fatalf("insumo compartido: %v", err)
	}
	if _, err := svc.AddOrder(session, nil, 1, line(dishes[0], 2), ""); err != nil {
		t.Fatal(err)
	}
	menu, _ = svc.MenuAvailability(1, []uint{dishes[1].ID})
	if menu[0].Sellable {
		t.Fatalf("con 0,2 kg libres no sale otra porción: %+v", menu[0])
	}

	// En «permitir» no hay tope.
	if err := recipesvc.SaveConsumptionSettings(db, recipesvc.ConsumptionSettings{Consume: true, StockPolicy: recipesvc.PolicyAllow}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddOrder(session, nil, 1, line(dishes[1], 5), ""); err != nil {
		t.Fatalf("con «permitir» no se bloquea: %v", err)
	}
}
