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
