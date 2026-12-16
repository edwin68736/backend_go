package service

import (
	"testing"
	"time"

	"tukifac/pkg/database"
)

func TestContactActivity(t *testing.T) {
	db := profileSalesDB(t)
	for _, q := range []string{
		`CREATE TABLE tenant_sale_payments (id integer primary key, sale_id integer, method text, amount real, reference text, notes text, cash_session_id integer, created_at datetime)`,
		`CREATE TABLE tenant_sale_items (id integer primary key, sale_id integer, product_id integer, description text, unit text, quantity real)`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.AutoMigrate(&database.TenantQuotation{}, &database.TenantDespatch{}); err != nil {
		t.Fatal(err)
	}
	insertSale(t, db, sRow{id: 1, contact: 7, branch: 1, doc: "FACTURA", number: "F001-1", status: "paid", billing: "accepted", cur: "PEN", total: 100, day: 1})
	insertSale(t, db, sRow{id: 2, contact: 7, branch: 1, doc: "FACTURA", number: "F001-2", status: "credit", billing: "accepted", cur: "PEN", total: 80, day: 2})
	insertSale(t, db, sRow{id: 3, contact: 7, branch: 1, doc: "FACTURA", number: "F001-3", status: "cancelled", cur: "PEN", total: 500, day: 3})
	insertSale(t, db, sRow{id: 4, contact: 8, branch: 1, doc: "FACTURA", number: "F001-4", status: "paid", cur: "PEN", total: 9, day: 4})
	now := time.Now()
	for _, p := range [][]interface{}{{1, "efectivo", 100.0}, {2, "credito", 80.0}, {2, "detraccion_bn", 8.0}, {3, "efectivo", 500.0}, {4, "efectivo", 9.0}} {
		if err := db.Exec(`INSERT INTO tenant_sale_payments (sale_id, method, amount, created_at) VALUES (?,?,?,?)`, p[0], p[1], p[2], now).Error; err != nil {
			t.Fatal(err)
		}
	}
	pays, err := PaymentsFor(db, 7, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(pays) != 1 || pays[0].Amount != 100 || pays[0].SaleNumber != "F001-1" {
		t.Fatalf("solo el pago en efectivo de la venta vigente del cliente 7: %+v", pays)
	}

	// Productos: la venta anulada y la de otro cliente no cuentan.
	for _, it := range [][]interface{}{{1, 10, "Arroz", 2.0}, {2, 10, "Arroz", 3.0}, {1, 11, "Aceite", 1.0}, {3, 12, "Anulado", 9.0}, {4, 13, "Ajeno", 9.0}} {
		if err := db.Exec(`INSERT INTO tenant_sale_items (sale_id, product_id, description, unit, quantity) VALUES (?,?,?,?,?)`, it[0], it[1], it[2], "NIU", it[3]).Error; err != nil {
			t.Fatal(err)
		}
	}
	top, err := TopProductsFor(db, 7, 0, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(top) != 2 || top[0].Description != "Arroz" || top[0].Purchases != 2 || top[0].Quantity != 5 {
		t.Fatalf("top productos: %+v", top)
	}

	// Cotizaciones y guías por cliente.
	cid := uint(7)
	other := uint(8)
	for _, q := range []database.TenantQuotation{
		{BranchID: 1, ContactID: &cid, UserID: 1, SeriesID: 1, Series: "C001", Correlative: 1, Number: "C001-1", IssueDate: now, Total: 10, Currency: "PEN", Status: "draft"},
		{BranchID: 1, ContactID: &other, UserID: 1, SeriesID: 1, Series: "C001", Correlative: 2, Number: "C001-2", IssueDate: now, Total: 20, Currency: "PEN", Status: "draft"},
	} {
		q := q
		if err := db.Create(&q).Error; err != nil {
			t.Fatal(err)
		}
	}
	qs, err := QuotationsFor(db, 7, 0, 30)
	if err != nil || len(qs) != 1 || qs[0].Number != "C001-1" {
		t.Fatalf("cotizaciones: %+v %v", qs, err)
	}
	s1, s4 := uint(1), uint(4)
	for _, d := range []database.TenantDespatch{
		{SaleID: &s1, BranchID: 1, SeriesID: 1, Series: "T001", Correlative: 5, IssueDate: now, Status: "accepted"},
		{SaleID: &s4, BranchID: 1, SeriesID: 1, Series: "T001", Correlative: 6, IssueDate: now, Status: "accepted"},
	} {
		d := d
		if err := db.Create(&d).Error; err != nil {
			t.Fatal(err)
		}
	}
	ds, err := DespatchesFor(db, 7, 0, 30)
	if err != nil || len(ds) != 1 || ds[0].Number != "T001-5" {
		t.Fatalf("guías por la venta del cliente: %+v %v", ds, err)
	}
}
