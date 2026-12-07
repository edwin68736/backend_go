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

func TestAffectedDocTypes(t *testing.T) {
	cases := []struct {
		p    SaleListParams
		want string
	}{
		{SaleListParams{}, ""},
		{SaleListParams{SunatCodes: []string{"01", "03"}}, ""},
		{SaleListParams{SunatCodes: []string{"01"}}, "FACTURA"},
		{SaleListParams{SunatCodes: []string{"03"}}, "BOLETA"},
		{SaleListParams{DocType: "BOLETA"}, "BOLETA"},
	}
	for _, c := range cases {
		got := affectedDocTypes(c.p)
		if c.want == "" && got != nil || c.want != "" && (len(got) != 1 || got[0] != c.want) {
			t.Errorf("%+v: got %v want %q", c.p, got, c.want)
		}
	}
}

// «Solo facturas»: la NC de una boleta no debe restar.
func TestSaleService_List_Summary_SoloFacturasNoRestaNCdeBoletas(t *testing.T) {
	db := setupSaleListSummaryDB(t)
	if err := db.Create(&database.TenantDocumentSeries{SunatCode: "01"}).Error; err != nil {
		t.Skip("modelo de series no creable en este esquema:", err)
	}
	var fs database.TenantDocumentSeries
	db.First(&fs)
	bs := database.TenantDocumentSeries{SunatCode: "03"}
	db.Create(&bs)
	now := time.Now()
	mk := func(s database.TenantSale) uint {
		s.BranchID, s.UserID, s.IssueDate, s.Status = 1, 1, now, "paid"
		db.Create(&s)
		return s.ID
	}
	fac := mk(database.TenantSale{Number: "F001-1", DocType: "FACTURA", Total: 1000, SeriesID: fs.ID})
	bol := mk(database.TenantSale{Number: "B001-1", DocType: "BOLETA", Total: 500, SeriesID: bs.ID})
	mk(database.TenantSale{Number: "FC01-1", DocType: "NOTA_CREDITO", Total: 30, BillingStatus: "accepted", OriginalSaleID: &fac})
	mk(database.TenantSale{Number: "BC01-1", DocType: "NOTA_CREDITO", Total: 20, BillingStatus: "accepted", OriginalSaleID: &bol})

	_, _, sum, err := NewSaleService(db).List(SaleListParams{SunatCodes: []string{"01"}})
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(sum.SumSunat-970) > 0.005 {
		t.Errorf("solo facturas: sum_sunat=%.2f want 970", sum.SumSunat)
	}
}

// Buscar por comprobante o cliente: la NC resta cuando coincide el comprobante que corrige, no el de la propia nota.
func TestSaleService_List_Summary_BusquedaRestaLaNCDelComprobante(t *testing.T) {
	db := setupSaleListSummaryDB(t)
	if err := db.AutoMigrate(&database.TenantContact{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	mk := func(s database.TenantSale) uint {
		s.BranchID, s.UserID, s.IssueDate, s.Status = 1, 1, now, "paid"
		if err := db.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	fac := mk(database.TenantSale{Series: "F001", Number: "00000040", Correlative: 40, DocType: "FACTURA", Total: 100})
	mk(database.TenantSale{Series: "F001", Number: "00000041", Correlative: 41, DocType: "FACTURA", Total: 500})
	mk(database.TenantSale{Series: "FC01", Number: "00000003", Correlative: 3, DocType: "NOTA_CREDITO", Total: 30, BillingStatus: "accepted", OriginalSaleID: &fac})

	for query, want := range map[string]float64{"F001": 570, "00000040": 70, "F001-40": 70, "00000041": 500} {
		_, _, sum, err := NewSaleService(db).List(SaleListParams{Query: query})
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		if math.Abs(sum.SumSunat-want) > 0.005 {
			t.Errorf("búsqueda %q: sum_sunat=%.2f want %.2f", query, sum.SumSunat, want)
		}
	}
}
