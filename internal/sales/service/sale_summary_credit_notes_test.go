package service

import (
	"math"
	"testing"
	"time"

	"tukifac/pkg/database"
)

func TestCreditNotesApplyTo(t *testing.T) {
	cases := []struct {
		name string
		p    SaleListParams
		want bool
	}{
		{"todos", SaleListParams{}, true},
		{"facturas+boletas", SaleListParams{SunatCodes: []string{"01", "03"}}, true},
		{"solo notas de venta", SaleListParams{SunatCodes: []string{"00"}}, false},
		{"metodo de pago", SaleListParams{PaymentMethod: "cash"}, false},
		{"solo anuladas", SaleListParams{CancelledFilter: "only"}, false},
		{"no anuladas", SaleListParams{CancelledFilter: "exclude"}, true},
		{"doc_type boleta", SaleListParams{DocType: "BOLETA"}, true},
		{"doc_type nota venta", SaleListParams{DocType: "NOTA_VENTA"}, false},
	}
	for _, c := range cases {
		if got := creditNotesApplyTo(c.p); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

// Un reporte «todos»: factura vigente, NC parcial aceptada sobre ella, NC de anulación (su original ya cancelled) y una nota de venta.
// SumSunat = factura - NC parcial; la NC de anulación no resta otra vez; la nota de venta va aparte.
func TestSaleService_List_Summary_BloquesSunatYNotaVenta(t *testing.T) {
	db := setupSaleListSummaryDB(t)
	now := time.Now()
	mk := func(s database.TenantSale) uint {
		s.BranchID, s.UserID, s.IssueDate = 1, 1, now
		if s.Status == "" {
			s.Status = "paid"
		}
		if err := db.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	fac := mk(database.TenantSale{Number: "F001-1", DocType: "FACTURA", Total: 1000})
	anul := mk(database.TenantSale{Number: "F001-2", DocType: "FACTURA", Total: 200, Status: "cancelled"})
	mk(database.TenantSale{Number: "FC01-1", DocType: "NOTA_CREDITO", Total: 30, BillingStatus: "accepted", OriginalSaleID: &fac})
	mk(database.TenantSale{Number: "FC01-2", DocType: "NOTA_CREDITO", Total: 200, BillingStatus: "accepted", Status: "cancelled", OriginalSaleID: &anul})
	mk(database.TenantSale{Number: "NV-1", DocType: "NOTA_VENTA", Total: 5})

	_, _, sum, err := NewSaleService(db).List(SaleListParams{})
	if err != nil {
		t.Fatal(err)
	}
	for name, p := range map[string][2]float64{
		"sunat_gross": {sum.SumSunatGross, 1000},
		"credit":      {sum.SumCreditNotes, 30},
		"sunat":       {sum.SumSunat, 970},
		"nota_venta":  {sum.SumNotaVenta, 5},
		"business":    {sum.SumBusiness, 975},
	} {
		if math.Abs(p[0]-p[1]) > 0.005 {
			t.Errorf("%s = %.2f, want %.2f", name, p[0], p[1])
		}
	}
}
