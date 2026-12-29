package service

import (
	"errors"
	"testing"
)

func TestTenantReport(t *testing.T) {
	svc := setupTenantListDB(t)
	for id, in := range map[uint]TenantProfileInput{
		1: {Seller: "Ana", StartDate: "2025-03-10", ChurnDate: "2025-04-02", ChurnReason: "Ya no quiere"},
		2: {Seller: "ana ", StartDate: "2025-03-20", ChurnDate: "2025-04-05", ChurnReason: "ya  no quiere"},
		3: {StartDate: "2025-04-01"},
	} {
		if _, err := svc.SaveProfile(id, in); err != nil {
			t.Fatal(err)
		}
	}
	r, err := svc.Report("2025-03", "2025-05")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Months) != 3 || r.Months[0].New != 2 || r.Months[1].New != 1 || r.Months[1].Churn != 2 || r.Months[2].New != 0 {
		t.Fatalf("meses: %+v", r.Months)
	}
	if r.TotalNew != 3 || r.TotalChurn != 2 {
		t.Fatalf("totales: %d %d", r.TotalNew, r.TotalChurn)
	}
	if len(r.NewBySeller) != 2 || r.NewBySeller[0].Count != 2 || r.NewBySeller[1].Label != "" {
		t.Fatalf("vendedores: %+v", r.NewBySeller)
	}
	if len(r.ChurnReasons) != 1 || r.ChurnReasons[0].Count != 2 {
		t.Fatalf("motivos: %+v", r.ChurnReasons)
	}
	for _, bad := range [][2]string{{"", "2025-05"}, {"2025-05", "2025-04"}, {"2000-01", "2026-01"}} {
		if _, err := svc.Report(bad[0], bad[1]); !errors.Is(err, ErrProfileInput) {
			t.Errorf("debió rechazar %v: %v", bad, err)
		}
	}
}
