package summary

import (
	"testing"

	"tukifac/pkg/database"
)

func TestDocumentsSincePaginatesSalesThenDespatches(t *testing.T) {
	db := memDB(t, "tenant_week_docs")
	if err := db.AutoMigrate(&database.TenantDocumentSeries{}, &database.TenantSale{}, &database.TenantDespatch{}, &database.TenantContact{}); err != nil {
		t.Fatal(err)
	}
	for id, code := range map[int]string{1: "01", 3: "00", 4: "09"} {
		mustExec(t, db, `INSERT INTO tenant_document_series (id, branch_id, doc_type, series, sunat_code) VALUES (?, 1, 'x', 'S', ?)`, id, code)
	}
	mustExec(t, db, `INSERT INTO tenant_contacts (id, doc_number, business_name) VALUES (7, '1', 'Cliente Demo')`)
	add := func(series int, n int, day, status string, deleted any) {
		mustExec(t, db, `INSERT INTO tenant_sales (branch_id, user_id, series_id, contact_id, doc_type, series, correlative, number, issue_date,
			subtotal, tax_amount, total, currency, status, billing_status, deleted_at) VALUES (1,1,?,7,'x','F001',?,'n',?,1,0,10,'PEN',?,'accepted',?)`,
			series, n, day+" 10:00:00", status, deleted)
	}
	add(1, 1, "2026-12-06", "paid", nil) // semana anterior
	add(1, 2, "2026-12-07", "paid", nil)
	add(1, 3, "2026-12-08", "cancelled", nil)
	add(3, 4, "2026-12-08", "paid", nil)          // nota de venta
	add(1, 5, "2026-12-08", "paid", "2026-12-08") // eliminada
	mustExec(t, db, `INSERT INTO tenant_despatches (branch_id, series_id, series, correlative, issue_date, status) VALUES (1,4,'T001',9,'2026-12-09 10:00:00','accepted')`)

	p1, err := DocumentsSince(db, "2026-12-07", 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if p1.Total != 3 || p1.ByType["01"] != 2 || p1.ByType["09"] != 1 || len(p1.Items) != 2 {
		t.Fatalf("página 1: %+v", p1)
	}
	if p1.Items[0].Number != 3 || !p1.Items[0].Voided || p1.Items[0].Customer != "Cliente Demo" {
		t.Fatalf("primera fila: %+v", p1.Items[0])
	}
	p2, err := DocumentsSince(db, "2026-12-07", 2, 2)
	if err != nil || len(p2.Items) != 1 || p2.Items[0].Series != "T001" || p2.Items[0].Number != 9 {
		t.Fatalf("página 2: %+v %v", p2, err)
	}
}
