package handler

import (
	"testing"
	"time"

	recservice "tukifac/internal/receivables/service"
)

func TestBuildDebtSummary(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	past := now.AddDate(0, 0, -15)
	soon := now.AddDate(0, 0, 5)
	later := now.AddDate(0, 0, 40)
	rows := []recservice.ReceivableRow{
		{Currency: "PEN", DirectDue: 100, IsOverdue: true, DueDate: &past},
		{Currency: "PEN", DirectDue: 50.005, DueDate: &later},
		{Currency: "PEN", DirectDue: 25, NextInstallmentDue: &soon, DueDate: &later},
		{Currency: "USD", DirectDue: 10},
		{Currency: "PEN", DirectDue: 0, IsOverdue: true, DueDate: &past}, // ya saldada: no cuenta
	}
	d := buildDebtSummary(&recservice.StatementResult{TotalDue: 400, SpotPending: 12}, rows, now)
	if len(d.ByCurrency) != 2 || d.ByCurrency[0].Currency != "PEN" || d.ByCurrency[1].Currency != "USD" {
		t.Fatalf("monedas: %+v", d.ByCurrency)
	}
	pen := d.ByCurrency[0]
	if pen.DirectDue != 175.01 || pen.Overdue != 100 || pen.CountOpen != 3 || pen.CountOverdue != 1 {
		t.Fatalf("PEN: %+v", pen)
	}
	if d.MaxDaysOverdue != 15 {
		t.Fatalf("días de atraso: %d", d.MaxDaysOverdue)
	}
	if d.NextDueDate == nil || !d.NextDueDate.Equal(soon) {
		t.Fatalf("próximo vencimiento debe ser la cuota (%v): %v", soon, d.NextDueDate)
	}
	if d.TotalDuePEN != 400 || d.SpotPending != 12 {
		t.Fatalf("totales: %+v", d)
	}
}

func TestBuildDebtSummary_Aging(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	ago := func(d int) *time.Time { t := now.AddDate(0, 0, -d); return &t }
	later := now.AddDate(0, 0, 10)
	rows := []recservice.ReceivableRow{
		{Currency: "PEN", DirectDue: 10, IsOverdue: true, DueDate: ago(5)},   // 1-30
		{Currency: "PEN", DirectDue: 20, IsOverdue: true, DueDate: ago(45)},  // 31-60
		{Currency: "PEN", DirectDue: 30, IsOverdue: true, DueDate: ago(75)},  // 61-90
		{Currency: "PEN", DirectDue: 40, IsOverdue: true, DueDate: ago(200)}, // +90
		{Currency: "PEN", DirectDue: 50, DueDate: &later},                    // por vencer
		{Currency: "PEN", DirectDue: 5},                                      // sin vencimiento: por vencer
		{Currency: "USD", DirectDue: 7, IsOverdue: true, DueDate: ago(31)},   // 31-60 (USD aparte)
	}
	d := buildDebtSummary(nil, rows, now)
	if len(d.Aging) != 2 {
		t.Fatalf("aging: %+v", d.Aging)
	}
	pen := d.Aging[0]
	if pen.D1to30 != 10 || pen.D31to60 != 20 || pen.D61to90 != 30 || pen.D90Plus != 40 || pen.NotDue != 55 {
		t.Fatalf("PEN: %+v", pen)
	}
	if usd := d.Aging[1]; usd.Currency != "USD" || usd.D31to60 != 7 {
		t.Fatalf("USD: %+v", usd)
	}
}
