package service

import (
	"testing"
	"time"

	"gorm.io/gorm"
)

func profileSalesDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := setupContactServiceDB(t)
	if err := db.Exec(`CREATE TABLE tenant_sales (id integer primary key, contact_id integer, branch_id integer, doc_type text, number text,
		status text, billing_status text, currency text, total real, issue_date datetime, issued_from_nota_sale_id integer, deleted_at datetime)`).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

type sRow struct {
	id, contact, branch int
	doc, number, status, billing, cur string
	total                             float64
	day                               int
	parent                            int
}

func insertSale(t *testing.T, db *gorm.DB, r sRow) {
	t.Helper()
	d := time.Date(2026, 12, r.day, 10, 0, 0, 0, time.UTC)
	if err := db.Exec(`INSERT INTO tenant_sales (id, contact_id, branch_id, doc_type, number, status, billing_status, currency, total, issue_date, issued_from_nota_sale_id)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`, r.id, r.contact, r.branch, r.doc, r.number, r.status, r.billing, r.cur, r.total, d, r.parent).Error; err != nil {
		t.Fatal(err)
	}
}

func byCur(p *PurchasesSummary, cur string) CurrencyPurchases {
	for _, c := range p.ByCurrency {
		if c.Currency == cur {
			return c
		}
	}
	return CurrencyPurchases{}
}

// Reglas de «compras del cliente»: no cuentan anuladas ni borradores; la NV con comprobante hijo vigente cuenta una sola vez
// (el comprobante); la NC resta y no suma como compra; PEN y USD no se mezclan; otro cliente no entra.
func TestPurchasesFor_Rules(t *testing.T) {
	db := profileSalesDB(t)
	insertSale(t, db, sRow{id: 1, contact: 7, branch: 1, doc: "FACTURA", number: "F001-1", status: "paid", billing: "accepted", cur: "PEN", total: 100, day: 1})
	insertSale(t, db, sRow{id: 2, contact: 7, branch: 1, doc: "BOLETA", number: "B001-1", status: "credit", billing: "accepted", cur: "PEN", total: 50, day: 3})
	insertSale(t, db, sRow{id: 3, contact: 7, branch: 1, doc: "FACTURA", number: "F001-2", status: "cancelled", billing: "accepted", cur: "PEN", total: 999, day: 4})
	insertSale(t, db, sRow{id: 4, contact: 7, branch: 1, doc: "NOTA DE VENTA", number: "NV01-1", status: "paid", cur: "PEN", total: 200, day: 5})
	// comprobante hijo de la NV 4: cuenta el hijo (200), no la NV
	insertSale(t, db, sRow{id: 5, contact: 7, branch: 1, doc: "FACTURA", number: "F001-3", status: "paid", billing: "accepted", cur: "PEN", total: 200, day: 6, parent: 4})
	insertSale(t, db, sRow{id: 6, contact: 7, branch: 1, doc: "NOTA_CREDITO", number: "FC01-1", status: "paid", billing: "accepted", cur: "PEN", total: 30, day: 7})
	insertSale(t, db, sRow{id: 7, contact: 7, branch: 1, doc: "NOTA_CREDITO", number: "FC01-2", status: "paid", billing: "rejected", cur: "PEN", total: 40, day: 8})
	insertSale(t, db, sRow{id: 8, contact: 7, branch: 1, doc: "FACTURA", number: "F001-4", status: "draft", cur: "PEN", total: 77, day: 9})
	insertSale(t, db, sRow{id: 9, contact: 7, branch: 1, doc: "FACTURA", number: "F002-1", status: "paid", billing: "accepted", cur: "USD", total: 10, day: 10})
	insertSale(t, db, sRow{id: 10, contact: 8, branch: 1, doc: "FACTURA", number: "F001-9", status: "paid", billing: "accepted", cur: "PEN", total: 5000, day: 2})
	insertSale(t, db, sRow{id: 11, contact: 7, branch: 2, doc: "FACTURA", number: "F003-1", status: "paid", billing: "accepted", cur: "PEN", total: 1000, day: 11})

	p, err := PurchasesFor(db, 7, 0) // todas las sucursales
	if err != nil {
		t.Fatal(err)
	}
	pen := byCur(p, "PEN")
	// 100 + 50 + 200 (hijo) + 1000 (sucursal 2) = 1350 en 4 compras; NC aceptada 30 (la rechazada no resta)
	if pen.Count != 4 || pen.Total != 1350 || pen.CreditNotes != 30 || pen.Net != 1320 {
		t.Fatalf("PEN inesperado: %+v", pen)
	}
	if pen.AvgTicket != 337.5 {
		t.Fatalf("ticket promedio: %v", pen.AvgTicket)
	}
	usd := byCur(p, "USD")
	if usd.Count != 1 || usd.Total != 10 {
		t.Fatalf("USD no debe mezclarse con PEN: %+v", usd)
	}
	if p.First == nil || p.First.Number != "F001-1" || p.Last == nil || p.Last.Number != "F003-1" {
		t.Fatalf("primera/última compra: %+v / %+v", p.First, p.Last)
	}

	// Filtrado por sucursal 1: no entra F003-1
	p1, err := PurchasesFor(db, 7, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := byCur(p1, "PEN"); got.Total != 350 || got.Count != 3 {
		t.Fatalf("sucursal 1: %+v", got)
	}

	// Cliente sin compras: listas vacías, sin referencias
	p0, err := PurchasesFor(db, 99, 0)
	if err != nil || len(p0.ByCurrency) != 0 || p0.First != nil || p0.Last != nil {
		t.Fatalf("sin compras: %+v %v", p0, err)
	}
}

// El perfil debe abrirse aunque el cliente haya sido eliminado (borrado lógico): tiene historial.
func TestGetForProfile_IncludesDeletedContact(t *testing.T) {
	db := setupContactServiceDB(t)
	svc := NewContactService(db)
	c, err := svc.Create(ContactInput{Type: "customer", DocType: "6", DocNumber: "20123456789", BusinessName: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(c).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetByID(c.ID); err == nil {
		t.Fatal("GetByID no debería ver el eliminado")
	}
	got, err := svc.GetForProfile(c.ID)
	if err != nil || got.ID != c.ID {
		t.Fatalf("GetForProfile debe devolverlo: %v", err)
	}
}
