package service_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	billingsvc "tukifac/internal/billing/service"
	salesvc "tukifac/internal/sales/service"
	"tukifac/pkg/database"
	"tukifac/pkg/tax"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupLineBaseDB(t *testing.T) (*gorm.DB, uint) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []interface{}{
		&database.TenantCompanyConfig{}, &database.TenantDocumentSeries{}, &database.TenantContact{},
		&database.TenantSale{}, &database.TenantSaleItem{}, &database.TenantSalePayment{},
		&database.TenantCashSession{}, &database.TenantPaymentMethod{}, &database.TenantProduct{},
		&database.TenantBranch{}, &database.TenantInventoryOperationType{},
	} {
		if err := db.AutoMigrate(m); err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []interface{}{
		&database.TenantCompanyConfig{ID: 1, SunatEnabled: true, TaxRate: 18},
		&database.TenantPaymentMethod{Code: "cash", Name: "Efectivo", IsSystem: true, Active: true},
		&database.TenantCashSession{BranchID: 1, UserID: 1, OpenedBy: 1, Status: "open", OpenedAt: time.Now()},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	contact := database.TenantContact{BusinessName: "CLIENTE DE PRUEBA S.R.L.", DocType: "6", DocNumber: "20000000001"}
	if err := db.Create(&contact).Error; err != nil {
		t.Fatal(err)
	}
	return db, contact.ID
}

// sellWithGift registra por SaleService.Create una línea pagada y otra «regalada» con descuento porcentual.
func sellWithGift(t *testing.T, db *gorm.DB, contactID uint, sunatCode, series string, qty, price, percent float64) (*database.TenantSale, error) {
	t.Helper()
	s := database.TenantDocumentSeries{BranchID: 1, DocType: series, SunatCode: sunatCode, Series: series, Correlative: 1, Active: true}
	if err := db.Create(&s).Error; err != nil {
		t.Fatal(err)
	}
	line := func(name string, q, p, pct float64) salesvc.SaleItemInput {
		it := salesvc.SaleItemInput{Code: name, Description: name, Unit: "NIU", Quantity: q, UnitPrice: p,
			IgvAffectationType: "10", PriceIncludesIgv: true}
		if pct > 0 {
			it.LineDiscountMode, it.LineDiscountValue = "percent", pct
		}
		return it
	}
	return salesvc.NewSaleService(db).Create(salesvc.CreateSaleInput{
		BranchID: 1, UserID: 1, ContactID: &contactID, SeriesID: s.ID, DocType: sunatCode,
		IssueDate: time.Now(), Currency: "PEN", TaxConfig: tax.DefaultConfig(),
		Payments: []salesvc.PaymentInput{{Method: "cash", Amount: 1000}},
		Items:    []salesvc.SaleItemInput{line("PAGADA", 69, 9.5, 0), line("REGALO", qty, price, percent)},
	})
}

func TestLineBaseZero_RejectedBeforeReservingNumber(t *testing.T) {
	for _, tc := range []struct {
		name, sunatCode, series string
		qty, price, percent     float64
	}{
		{"factura 99.99% (FF02-15)", "01", "FF01", 6, 9.5, 99.99},
		{"boleta 99.99%", "03", "B001", 6, 9.5, 99.99},
		{"factura 100%", "01", "FF01", 6, 9.5, 100},
		{"99.9% sobre un sol", "01", "FF01", 1, 1, 99.9},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, contactID := setupLineBaseDB(t)
			_, err := sellWithGift(t, db, contactID, tc.sunatCode, tc.series, tc.qty, tc.price, tc.percent)
			if err == nil || !strings.Contains(err.Error(), "«REGALO»") {
				t.Fatalf("esperaba rechazo nombrando la línea, got %v", err)
			}
			var sales int64
			db.Model(&database.TenantSale{}).Count(&sales)
			var s database.TenantDocumentSeries
			db.First(&s)
			if sales != 0 || s.Correlative != 1 {
				t.Fatalf("no debe guardar venta ni gastar correlativo: ventas=%d correlativo=%d", sales, s.Correlative)
			}
		})
	}
}

// Lo que sí se acepta llega al payload de SUNAT con base mayor a cero.
func TestLineBaseAboveZero_ReachesPayload(t *testing.T) {
	db, contactID := setupLineBaseDB(t)
	sale, err := sellWithGift(t, db, contactID, "01", "FF01", 6, 9.5, 99.9)
	if err != nil {
		t.Fatalf("99.9%% sobre S/ 57 deja 0.05 y debe aceptarse: %v", err)
	}
	var items []database.TenantSaleItem
	db.Where("sale_id = ?", sale.ID).Order("id").Find(&items)
	details, err := billingsvc.BuildInvoiceDetailsFromSaleItems(items, 18, func(u string) string { return u })
	if err != nil {
		t.Fatal(err)
	}
	if len(details) != 2 || details[1].MtoBaseIgv != 0.05 {
		t.Fatalf("base del regalo en el payload: %+v", details)
	}
}

// La nota de venta no va a SUNAT: se sigue pudiendo registrar.
func TestLineBaseZero_NotaDeVentaAllowed(t *testing.T) {
	db, contactID := setupLineBaseDB(t)
	if _, err := sellWithGift(t, db, contactID, "00", "NV01", 6, 9.5, 100); err != nil {
		t.Fatalf("la nota de venta no debe bloquearse: %v", err)
	}
}
