package service

import (
	"math"
	"testing"
	"time"

	"tukifac/pkg/database"
	"tukifac/pkg/tax"
)

// Contrato con Tukichef: el cajero escribe el descuento en monto sobre lo que paga el cliente (S/ 10 sobre S/ 30
// con IGV incluido) y el frontend lo convierte a base (10 / 1.18 = 8.47) antes de enviarlo. El servidor lo aplica
// sobre la base: el total queda en S/ 20.00 y el comprobante declara el descuento sobre la base.
func TestBillTable_DescuentoMontoConvertidoPorFrontend(t *testing.T) {
	db, table := setupTableSessionTestDB(t)
	svc := New(db)
	sess, err := svc.OpenTableExtended(openInput(table.ID))
	if err != nil {
		t.Fatal(err)
	}
	db.Create(&database.TenantComanda{SessionID: sess.ID, ProductCode: "P1", ProductName: "Lomo", Quantity: 1, UnitPrice: 30, Status: "pendiente", IgvAffectationType: "10"})
	series := seedSplitBillSeries(t, db)
	res, err := svc.BillTable(BillInput{SessionID: sess.ID, UserID: 1, SeriesID: series.ID, DocType: "03", IssueDate: time.Now(),
		DiscountMode: "amount", DiscountValue: 8.47, DiscountAmount: 8.47,
		Payments: []PaymentInput{{Method: "cash", Amount: 20}}}, tax.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	var sale database.TenantSale
	if err := db.Where("number = ?", res.Number).First(&sale).Error; err != nil {
		t.Fatal(err)
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 0.011 }
	if !near(sale.Total, 20) || !near(sale.Subtotal, 16.95) || !near(sale.TaxAmount, 3.05) || !near(sale.GlobalDiscountAmount, 8.47) || sale.GlobalDiscountMode != "amount" {
		t.Errorf("venta con descuento: total=%v sub=%v igv=%v desc=%v modo=%q", sale.Total, sale.Subtotal, sale.TaxAmount, sale.GlobalDiscountAmount, sale.GlobalDiscountMode)
	}
}
