package service

import (
	"encoding/json"
	"testing"
	"time"

	rsvc "tukifac/internal/restaurant/service"
	salesvc "tukifac/internal/sales/service"
	"tukifac/pkg/database"
	"tukifac/pkg/datespe"
	"tukifac/pkg/tax"
)

// Flujo real (POS de Tukichef y cobro de mesa → venta → emisión) con la empresa ya en 15 %: lo fechado en 2026
// sale con 10.5 % y lo fechado en 2027 con 15 %, en la venta guardada y en el comprobante enviado.
func TestIgvSegunFechaDeEmision(t *testing.T) {
	f := newRecipeFlow(t)
	must(t, f.db.Model(&database.TenantCompanyConfig{}).Where("1 = 1").Update("tax_rate", 15).Error)
	var cfg database.TenantCompanyConfig
	must(t, f.db.First(&cfg).Error)

	noon := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 12, 0, 0, 0, datespe.Location()) }
	old, cur := noon(2026, 12, 31), noon(2027, 1, 1)

	checkout := func(docType string, series uint, issue time.Time) *database.TenantSale {
		contact := f.contact
		sale, err := rsvc.NewRestaurantPOSCheckoutService(f.db).Checkout(rsvc.POSCheckoutInput{
			BranchID: 1, UserID: 1, OrderType: rsvc.OrderTypeQuickSale, Items: []rsvc.NewOrderItem{item(f.burger, 1)},
			SeriesID: series, DocType: docType, ContactID: &contact, Payments: cashPay(), IssueDate: issue,
		}, tax.LoadFromDB(f.db))
		must(t, err)
		return sale
	}
	table := func(issue time.Time) *database.TenantSale {
		session, comandas := f.open(item(f.burger, 1))
		sale, err := rsvc.New(f.db).BillTable(rsvc.BillInput{SessionID: session, UserID: 1, SeriesID: f.nvSeries,
			DocType: "NOTA_VENTA", Payments: cashPay(), ComandaIDs: []uint{comandas[0].ID}, CloseSession: true, IssueDate: issue}, tax.LoadFromDB(f.db))
		must(t, err)
		return sale
	}
	wantSale := func(step string, sale *database.TenantSale, rate float64) {
		t.Helper()
		var items []database.TenantSaleItem
		must(t, f.db.Where("sale_id = ?", sale.ID).Find(&items).Error)
		for _, it := range items {
			if it.TaxRate != rate {
				t.Fatalf("%s: tasa de la línea %v, se esperaba %v", step, it.TaxRate, rate)
			}
		}
		if base := round2(sale.Total / (1 + rate/100)); round2(sale.TaxAmount) != round2(sale.Total-base) {
			t.Fatalf("%s: total %v con IGV %v no corresponde a %v %%", step, sale.Total, sale.TaxAmount, rate)
		}
	}
	wantPayload := func(step string, sale *database.TenantSale, rate float64) {
		t.Helper()
		_, err := f.billing.emitInvoiceDocument(sale.ID, &cfg)
		must(t, err)
		var inv database.TenantInvoice
		must(t, f.db.Where("sale_id = ?", sale.ID).First(&inv).Error)
		var payload struct {
			Details []struct{ PorcentajeIgv float64 }
		}
		must(t, json.Unmarshal([]byte(inv.PayloadJSON), &payload))
		if len(payload.Details) == 0 || payload.Details[0].PorcentajeIgv != rate {
			t.Fatalf("%s: payload %+v, se esperaba porcentajeIgv %v", step, payload.Details, rate)
		}
	}

	for _, c := range []struct {
		name  string
		issue time.Time
		rate  float64
	}{{"2026", old, 10.5}, {"2027", cur, 15}} {
		boleta := checkout("BOLETA", f.boletaSeries, c.issue)
		wantSale("boleta "+c.name, boleta, c.rate)
		wantPayload("boleta "+c.name, boleta, c.rate)
		wantSale("mesa "+c.name, table(c.issue), c.rate)
		wantSale("nota de venta "+c.name, checkout("NOTA_VENTA", f.nvSeries, c.issue), c.rate)
	}

	// Nota de venta de 2026 convertida hoy: la tasa la decide la fecha que termine llevando el comprobante.
	nv := checkout("NOTA_VENTA", f.nvSeries, old)
	boleta, err := salesvc.NewSaleService(f.db).IssueElectronicFromNota(nv.ID, f.boletaSeries, 1, "", 0, nil)
	must(t, err)
	want := 15.0
	if boleta.IssueDate.In(datespe.Location()).Year() < 2027 {
		want = 10.5
	}
	wantSale("conversión de nota de venta", boleta, want)
	wantPayload("conversión de nota de venta", boleta, want)
	if boleta.Total != nv.Total {
		t.Fatalf("la conversión cambió el total: nota %v, boleta %v", nv.Total, boleta.Total)
	}
}
