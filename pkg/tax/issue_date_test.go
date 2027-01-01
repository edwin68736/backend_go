package tax

import (
	"testing"
	"time"
)

func TestForIssueDate(t *testing.T) {
	lima := time.FixedZone("PET", -5*3600)
	cases := []struct {
		name  string
		rate  float64
		issue time.Time
		want  float64
	}{
		{"15 con fecha 2026", 15, time.Date(2026, 12, 31, 23, 59, 0, 0, lima), 10.5},
		{"15 desde 2027", 15, time.Date(2027, 1, 1, 0, 0, 0, 0, lima), 15},
		{"el día se mira en Perú", 15, time.Date(2027, 1, 1, 3, 0, 0, 0, time.UTC), 10.5},
		{"sin fecha", 15, time.Time{}, 15},
		{"régimen general no cambia", 18, time.Date(2026, 12, 31, 12, 0, 0, 0, lima), 18},
		{"empresa aún en 10.5 no cambia", 10.5, time.Date(2027, 1, 1, 12, 0, 0, 0, lima), 10.5},
	}
	for _, c := range cases {
		if got := (Config{TaxRate: c.rate}).ForIssueDate(c.issue).TaxRate; got != c.want {
			t.Errorf("%s: %v, se esperaba %v", c.name, got, c.want)
		}
	}
}
