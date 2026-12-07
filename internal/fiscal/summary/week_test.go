package summary

import (
	"testing"
	"time"
)

func TestWeekWindow(t *testing.T) {
	lima := time.FixedZone("Lima", -5*3600)
	cases := []struct {
		now          time.Time
		open         bool
		monday, week string
	}{
		{time.Date(2026, 12, 7, 12, 0, 0, 0, lima), false, "2026-12-07", "2026-W50"},   // lunes
		{time.Date(2026, 12, 11, 17, 59, 0, 0, lima), false, "2026-12-07", "2026-W50"}, // viernes antes de las 6
		{time.Date(2026, 12, 11, 18, 0, 0, 0, lima), true, "2026-12-07", "2026-W50"},
		{time.Date(2026, 12, 12, 8, 0, 0, 0, lima), true, "2026-12-07", "2026-W50"},   // sábado
		{time.Date(2026, 12, 13, 23, 59, 0, 0, lima), true, "2026-12-07", "2026-W50"}, // domingo
		{time.Date(2027, 1, 2, 9, 0, 0, 0, lima), true, "2026-12-28", "2026-W53"},     // cruza el año
	}
	for _, c := range cases {
		open, monday, week := WeekWindow(c.now)
		if open != c.open || monday != c.monday || week != c.week {
			t.Errorf("%s: got %v %s %s, want %v %s %s", c.now, open, monday, week, c.open, c.monday, c.week)
		}
	}
}

func TestCountSince(t *testing.T) {
	db := tenantDB(t, "tenant_week")
	addSale(t, db, 1, "2026-12-06", 10, "rejected", false) // semana anterior: no afecta
	addSale(t, db, 1, "2026-12-07", 10, "accepted", false)
	addSale(t, db, 3, "2026-12-08", 10, "pending", false) // nota de venta: no cuenta
	addSale(t, db, 2, "2026-12-08", 10, "pending", true)  // eliminada: no cuenta
	mustExec(t, db, `INSERT INTO tenant_despatches (series_id, issue_date, status) VALUES (4, '2026-12-09 09:00:00', 'accepted')`)

	check := func(wantTotal, wantBad int) {
		t.Helper()
		total, bad, err := CountSince(db, "2026-12-07")
		if err != nil || total != wantTotal || bad != wantBad {
			t.Fatalf("total=%d bad=%d err=%v; want %d %d", total, bad, err, wantTotal, wantBad)
		}
	}
	check(2, 0)
	for i, st := range []string{"pending", "sent", "error", "rejected", ""} {
		addSale(t, db, 5, "2026-12-10", 10, st, false)
		check(3+i, 1+i)
	}
}
