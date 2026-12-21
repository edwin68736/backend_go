package service

import (
	"testing"
	"time"

	"tukifac/pkg/datespe"
)

func TestResolveElectronicIssueDate(t *testing.T) {
	loc := datespe.Location()
	now := time.Date(2026, 10, 22, 15, 0, 0, 0, loc)
	old := time.Date(2026, 10, 10, 12, 0, 0, 0, loc)
	cases := []struct {
		name, raw string
		nota      time.Time
		wantErr   bool
		wantDay   string
	}{
		{"hoy", "2026-10-22", old, false, "2026-10-22"},
		{"hace 3 días", "2026-10-19", old, false, "2026-10-19"},
		{"hace 4 días", "2026-10-18", old, true, ""},
		{"futura", "2026-10-23", old, true, ""},
		{"inválida", "22/10/2026", old, true, ""},
		{"vacía con nota vieja usa hoy", "", old, false, "2026-10-22"},
		{"vacía con nota reciente conserva su fecha", "", time.Date(2026, 10, 21, 9, 0, 0, 0, loc), false, "2026-10-21"},
	}
	for _, c := range cases {
		got, err := resolveElectronicIssueDate(c.raw, c.nota, now)
		if (err != nil) != c.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", c.name, err, c.wantErr)
			continue
		}
		if err == nil && got.In(loc).Format("2006-01-02") != c.wantDay {
			t.Errorf("%s: día = %s, want %s", c.name, got.In(loc).Format("2006-01-02"), c.wantDay)
		}
	}
}

// El vencimiento de una NV al contado (= su emisión) acompaña a la emisión elegida del comprobante; un plazo explícito se respeta.
func TestElectronicDueDate(t *testing.T) {
	loc := datespe.Location()
	day := func(d int) time.Time { return time.Date(2026, 11, d, 12, 0, 0, 0, loc) }

	nvIssue, chosen := day(13), day(10)
	notaDue := day(13) // contado: vence el día de su emisión
	if got := electronicDueDate(&notaDue, nvIssue, chosen); got == nil || !got.Equal(chosen) {
		t.Fatalf("contado: el vencimiento debe ser la emisión elegida (10/11), got %v", got)
	}

	plazo := day(28) // plazo propio de la nota: se respeta
	if got := electronicDueDate(&plazo, nvIssue, chosen); got == nil || !got.Equal(plazo) {
		t.Fatalf("plazo explícito debe respetarse, got %v", got)
	}
	if got := electronicDueDate(nil, nvIssue, chosen); got != nil {
		t.Fatalf("sin vencimiento debe seguir sin vencimiento, got %v", got)
	}
}

func TestResolveSaleIssueDate(t *testing.T) {
	loc := datespe.Location()
	now := time.Date(2026, 12, 21, 23, 30, 0, 0, loc) // 23:30 Lima: en UTC ya es 22-dic
	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 12, 0, 0, 0, loc) }

	got, err := ResolveSaleIssueDate("", now.UTC())
	if err != nil || !got.Equal(day(2026, 12, 21)) {
		t.Fatalf("vacía debe ser hoy en Lima (21-dic), got %v err %v", got, err)
	}
	if got, err = ResolveSaleIssueDate("2026-12-18", now); err != nil || !got.Equal(day(2026, 12, 18)) {
		t.Fatalf("fecha atrasada se respeta, got %v err %v", got, err)
	}
	if got, err = ResolveSaleIssueDate("2026-12-21", now); err != nil || !got.Equal(day(2026, 12, 21)) {
		t.Fatalf("hoy se respeta, got %v err %v", got, err)
	}
	if _, err = ResolveSaleIssueDate("2027-12-18", now); err == nil {
		t.Fatal("el caso del tenant bebidas (año adelantado) debe rechazarse")
	}
	if _, err = ResolveSaleIssueDate("2026-12-22", now); err == nil {
		t.Fatal("mañana es futura")
	}
	if got, err = ResolveSaleIssueDate("basura", now); err != nil || !got.Equal(day(2026, 12, 21)) {
		t.Fatalf("formato inválido = no enviada, got %v err %v", got, err)
	}
}
