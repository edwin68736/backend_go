package salestotals

import (
	"math"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"tukifac/pkg/database"
)

type tSale struct {
	ID                   uint `gorm:"primaryKey"`
	DocType              string
	Total                float64
	ServiceChargeAmount  float64
	Currency             string
	ExchangeRate         float64
	Status               string
	BillingStatus        string
	OriginalSaleID       *uint
	SeriesID             uint
	IssueDate            time.Time
	BranchID             uint
	UserID               uint
	IssuedFromNotaSaleID *uint
	DeletedAt            gorm.DeletedAt
}

func (tSale) TableName() string { return "tenant_sales" }

type tSeries struct {
	ID        uint `gorm:"primaryKey"`
	SunatCode string
}

func (tSeries) TableName() string { return "tenant_document_series" }

const (
	serFactura = 1
	serBoleta  = 2
	serNV      = 3
	serNC      = 4
)

var nov = time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&tSale{}, &tSeries{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&[]tSeries{{serFactura, "01"}, {serBoleta, "03"}, {serNV, "00"}, {serNC, "07"}})
	return db
}

func add(db *gorm.DB, s tSale) uint {
	if s.Status == "" {
		s.Status = "paid"
	}
	if s.IssueDate.IsZero() {
		s.IssueDate = nov
	}
	if s.Currency == "" {
		s.Currency = "PEN"
	}
	if s.DocType == "NOTA_CREDITO" && s.BillingStatus == "" {
		s.BillingStatus = "accepted"
	}
	db.Create(&s)
	return s.ID
}

func approx(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 0.005 {
		t.Errorf("%s = %.2f, want %.2f", name, got, want)
	}
}

func window() Filter {
	return Filter{From: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
}

// El caso de noviembre 2026: NC parcial sobre un comprobante vigente (resta), NC de anulación (el original ya está anulado: no se
// resta otra vez), NC rechazada (no cuenta) y una nota de venta (va aparte, no entra en Sunat).
func TestCompute_Noviembre(t *testing.T) {
	db := testDB(t)
	f1 := add(db, tSale{DocType: "FACTURA", Total: 1000, SeriesID: serFactura})
	add(db, tSale{DocType: "BOLETA", Total: 500, SeriesID: serBoleta})
	// anulada por NC de anulación: fuera del total, su NC tampoco resta
	anul := add(db, tSale{DocType: "BOLETA", Total: 200, Status: "cancelled", SeriesID: serBoleta})
	add(db, tSale{DocType: "NOTA_CREDITO", Total: 200, Status: "cancelled", OriginalSaleID: &anul, SeriesID: serNC})
	// NC parcial de 30 sobre una factura vigente
	add(db, tSale{DocType: "NOTA_CREDITO", Total: 30, OriginalSaleID: &f1, SeriesID: serNC})
	// NC rechazada y NC pendiente: no restan
	add(db, tSale{DocType: "NOTA_CREDITO", Total: 147, BillingStatus: "rejected", OriginalSaleID: &f1, SeriesID: serNC})
	add(db, tSale{DocType: "NOTA_CREDITO", Total: 99, BillingStatus: "pending", OriginalSaleID: &f1, SeriesID: serNC})
	// nota de venta
	add(db, tSale{DocType: "NOTA_VENTA", Total: 0.5, SeriesID: serNV})

	got, err := Compute(db, window())
	if err != nil {
		t.Fatal(err)
	}
	approx(t, "GrossSunat", got.GrossSunat, 1500)
	approx(t, "CreditNotes", got.CreditNotes, 30)
	approx(t, "Sunat", got.Sunat, 1470)
	approx(t, "NotaVenta", got.NotaVenta, 0.5)
	approx(t, "Business", got.Business, 1470.5)
}

// Una NV con comprobante hijo vigente cuenta una sola vez, como el comprobante (Sunat), no como nota de venta.
func TestCompute_NVConvertidaCuentaUnaVez(t *testing.T) {
	db := testDB(t)
	nv := add(db, tSale{DocType: "NOTA_VENTA", Total: 100, SeriesID: serNV})
	add(db, tSale{DocType: "BOLETA", Total: 100, SeriesID: serBoleta, IssuedFromNotaSaleID: &nv})

	got, _ := Compute(db, window())
	approx(t, "Sunat", got.Sunat, 100)
	approx(t, "NotaVenta", got.NotaVenta, 0)
	approx(t, "Business", got.Business, 100)
}

// Si el hijo se anula, la NV vuelve a contar.
func TestCompute_NVVuelveSiHijoSeAnula(t *testing.T) {
	db := testDB(t)
	nv := add(db, tSale{DocType: "NOTA_VENTA", Total: 100, SeriesID: serNV})
	add(db, tSale{DocType: "BOLETA", Total: 100, Status: "cancelled", SeriesID: serBoleta, IssuedFromNotaSaleID: &nv})

	got, _ := Compute(db, window())
	approx(t, "Sunat", got.Sunat, 0)
	approx(t, "NotaVenta", got.NotaVenta, 100)
}

// USD con TC se lleva a soles; la NC también.
func TestCompute_USDaSoles(t *testing.T) {
	db := testDB(t)
	f := add(db, tSale{DocType: "FACTURA", Total: 100, Currency: "USD", ExchangeRate: 3.5, SeriesID: serFactura})
	add(db, tSale{DocType: "NOTA_CREDITO", Total: 10, Currency: "USD", ExchangeRate: 3.5, OriginalSaleID: &f, SeriesID: serNC})

	got, _ := Compute(db, window())
	approx(t, "Sunat", got.Sunat, 315)
}

// Ventana por fecha de emisión de cada documento: la NC resta en SU mes, como el SIRE.
func TestCompute_NCenOtroMes(t *testing.T) {
	db := testDB(t)
	oct := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	f := add(db, tSale{DocType: "FACTURA", Total: 100, SeriesID: serFactura, IssueDate: oct})
	add(db, tSale{DocType: "NOTA_CREDITO", Total: 30, OriginalSaleID: &f, SeriesID: serNC}) // noviembre

	got, _ := Compute(db, window())
	approx(t, "Sunat nov", got.Sunat, -30)
	got, _ = Compute(db, Filter{From: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)})
	approx(t, "Sunat oct", got.Sunat, 100)
}

func TestCompute_FiltroSucursalYUsuario(t *testing.T) {
	db := testDB(t)
	add(db, tSale{DocType: "FACTURA", Total: 100, SeriesID: serFactura, BranchID: 1, UserID: 7})
	add(db, tSale{DocType: "FACTURA", Total: 50, SeriesID: serFactura, BranchID: 2, UserID: 8})

	f := window()
	f.BranchID = 1
	got, _ := Compute(db, f)
	approx(t, "branch1", got.Sunat, 100)
	f.BranchID, f.UserID = 0, 8
	got, _ = Compute(db, f)
	approx(t, "user8", got.Sunat, 50)
}

func TestCreditNotesPEN_PorDiaYSinRecargo(t *testing.T) {
	db := testDB(t)
	f := add(db, tSale{DocType: "FACTURA", Total: 100, SeriesID: serFactura})
	add(db, tSale{DocType: "NOTA_CREDITO", Total: 30, ServiceChargeAmount: 5, OriginalSaleID: &f, SeriesID: serNC})
	add(db, tSale{DocType: "NOTA_CREDITO", Total: 20, OriginalSaleID: &f, SeriesID: serNC, IssueDate: nov.AddDate(0, 0, 1)})

	fl := window()
	v, err := CreditNotesPEN(db, fl)
	if err != nil {
		t.Fatal(err)
	}
	approx(t, "con recargo", v, 50)
	fl.ExcludeServiceCharge = true
	v, _ = CreditNotesPEN(db, fl)
	approx(t, "sin recargo", v, 45)

	byDay, err := CreditNotesByDay(db, window())
	if err != nil {
		t.Fatal(err)
	}
	approx(t, "dia 10", byDay["2026-11-10"], 30)
	approx(t, "dia 11", byDay["2026-11-11"], 20)
}

func TestSumByKind(t *testing.T) {
	db := testDB(t)
	add(db, tSale{DocType: "FACTURA", Total: 100, SeriesID: serFactura})
	add(db, tSale{DocType: "FACTURA", Total: 70, Status: "cancelled", SeriesID: serFactura})
	add(db, tSale{DocType: "NOTA_VENTA", Total: 5, SeriesID: serNV})
	add(db, tSale{DocType: "NOTA_CREDITO", Total: 30, SeriesID: serNC})

	sunat, nv, err := SumByKind(db.Model(&database.TenantSale{}))
	if err != nil {
		t.Fatal(err)
	}
	approx(t, "sunat", sunat, 100)
	approx(t, "nv", nv, 5)
}
