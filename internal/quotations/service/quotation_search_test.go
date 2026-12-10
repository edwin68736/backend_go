package service

import (
	"testing"
	"time"

	"tukifac/pkg/database"
)

// El buscador del listado de cotizaciones encuentra por serie/número, RUC/DNI, razón social,
// nombre comercial y observaciones, sin romper el filtro por sucursal/estado.
func TestQuotationListSearchByNumberDocumentAndName(t *testing.T) {
	e := newQuotationEnv(t)

	other := database.TenantContact{Type: "customer", DocType: "6", DocNumber: "20123456789",
		BusinessName: "Constructora Andina SAC", TradeName: "Andina Obras", Active: true}
	if err := e.db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}

	mk := func(contact uint, notes string) *database.TenantQuotation {
		t.Helper()
		q, err := e.create(t, []QuotationItemInput{manualItem(nil)}, func(in *CreateQuotationInput) {
			c := contact
			in.ContactID = &c
			in.Notes = notes
		})
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	q1 := mk(e.contact, "entrega en obra")
	q2 := mk(other.ID, "")
	_ = time.Now()

	find := func(term string) map[uint]bool {
		t.Helper()
		rows, _, err := e.svc.List(QuotationListParams{Query: term, Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		got := map[uint]bool{}
		for _, r := range rows {
			got[r.ID] = true
		}
		return got
	}
	only := func(label, term string, want *database.TenantQuotation) {
		t.Helper()
		got := find(term)
		if len(got) != 1 || !got[want.ID] {
			t.Fatalf("%s (%q): got %v, want solo %d", label, term, got, want.ID)
		}
	}

	only("RUC del cliente", "10726187938", q1)
	only("RUC parcial", "2012345", q2)
	only("razón social", "constructora", q2)
	only("nombre comercial", "Andina Obras", q2)
	only("razón social del otro", "Cliente Real", q1)
	only("observaciones", "entrega", q1)
	only("número completo", q1.Number, q1)
	only("serie y correlativo sin ceros", "COT1-2", q2)
	only("serie y correlativo con espacio y minúsculas", "cot1 2", q2)

	if got := find("COT1"); len(got) != 2 {
		t.Fatalf("la serie sola trae las dos: %v", got)
	}
	if got := find("zzz-no-existe"); len(got) != 0 {
		t.Fatalf("sin coincidencias: %v", got)
	}

	// El OR de la búsqueda no debe saltarse el filtro de sucursal.
	rows, _, err := e.svc.List(QuotationListParams{Query: "COT1", BranchID: 99, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("otra sucursal no debe ver nada: %d", len(rows))
	}
}
