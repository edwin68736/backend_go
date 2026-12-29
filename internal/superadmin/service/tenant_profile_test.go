package service

import (
	"errors"
	"strings"
	"testing"

	"tukifac/pkg/database"
)

func TestTenantProfileAndNotes(t *testing.T) {
	svc := setupTenantListDB(t)

	p, notes, err := svc.GetProfile(1)
	if err != nil || p.Seller != "" || len(notes) != 0 {
		t.Fatalf("ficha nueva: %+v %v %v", p, notes, err)
	}
	if _, _, err := svc.GetProfile(99); !errors.Is(err, ErrProfileTenantNotFound) {
		t.Fatalf("empresa inexistente: %v", err)
	}
	for _, bad := range []TenantProfileInput{
		{Seller: strings.Repeat("ñ", 81)},
		{StartDate: "31/12/2026"},
		{EntryType: "regalo"},
		{TaxRegime: "especial"},
		{Certificate: "otro"},
	} {
		if _, err := svc.SaveProfile(1, bad); !errors.Is(err, ErrProfileInput) {
			t.Errorf("debió rechazar %+v: %v", bad, err)
		}
	}
	if _, err := svc.SaveProfile(1, TenantProfileInput{Seller: " Edwin ", Channel: "Tukifac", ContactPhone: "900111222", StartDate: "2025-03-01", EntryType: "free_3"}); err != nil {
		t.Fatal(err)
	}
	// Guardar de nuevo reemplaza (también permite vaciar campos) sin duplicar la fila.
	if _, err := svc.SaveProfile(1, TenantProfileInput{Seller: "Gabriel", ContactPhone: "900111222"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveProfile(2, TenantProfileInput{Channel: "ZContable"}); err != nil {
		t.Fatal(err)
	}
	p, _, _ = svc.GetProfile(1)
	if p.Seller != "Gabriel" || p.Channel != "" || p.StartDate != "" {
		t.Fatalf("ficha guardada: %+v", p)
	}

	if _, err := svc.AddNote(1, 5, "a@b.c", "   ", "", ""); !errors.Is(err, ErrProfileInput) {
		t.Fatalf("nota vacía: %v", err)
	}
	for _, n := range []string{"primera", "segunda"} {
		if _, err := svc.AddNote(1, 5, "a@b.c", n, "2027-01-05", ""); err != nil {
			t.Fatal(err)
		}
	}
	_, notes, _ = svc.GetProfile(1)
	if len(notes) != 2 || notes[0].Note != "segunda" {
		t.Fatalf("bitácora: %+v", notes)
	}

	for _, day := range []string{"2027-01-10", "2027-02-10"} {
		if _, err := svc.AddNote(2, 5, "a@b.c", "aviso", "", day); err != nil {
			t.Fatal(err)
		}
	}
	notices, err := svc.LastNoticesByTenantIDs([]uint{1, 2})
	if err != nil || len(notices) != 1 || notices[2].NoticeFor != "2027-02-10" {
		t.Fatalf("avisos: %+v %v", notices, err)
	}

	sellers, channels, err := svc.ProfileOptions()
	if err != nil || strings.Join(sellers, ",") != "Gabriel" || strings.Join(channels, ",") != "ZContable" {
		t.Fatalf("opciones: %v %v %v", sellers, channels, err)
	}

	names := func(p TenantListParams) string {
		rows, total, err := svc.List(p)
		if err != nil || int(total) != len(rows) {
			t.Fatalf("list %+v: %v total=%d", p, err, total)
		}
		out := []string{}
		for _, r := range rows {
			out = append(out, r.Name)
		}
		return strings.Join(out, ",")
	}
	for _, c := range []struct {
		p    TenantListParams
		want string
	}{
		{TenantListParams{Seller: "Gabriel"}, "Alfa"},
		{TenantListParams{Channel: "ZContable"}, "Beta"},
		{TenantListParams{Sort: "seller"}, "Alfa,Gamma,Beta"},
		{TenantListParams{Sort: "channel", Dir: "desc"}, "Beta,Gamma,Alfa"},
		{TenantListParams{Query: "900111"}, "Alfa"},
	} {
		if got := names(c.p); got != c.want {
			t.Errorf("%+v: %s want %s", c.p, got, c.want)
		}
	}
}

func TestTenantOnboardingPending(t *testing.T) {
	svc := setupTenantListDB(t)
	names := func(p TenantListParams) string {
		rows, _, err := svc.List(p)
		if err != nil {
			t.Fatalf("list %+v: %v", p, err)
		}
		out := []string{}
		for _, r := range rows {
			out = append(out, r.Name)
		}
		return strings.Join(out, ",")
	}
	if _, err := svc.SaveProfile(1, TenantProfileInput{TrainingAt: "05/01/2027"}); !errors.Is(err, ErrProfileInput) {
		t.Fatalf("fecha de capacitación inválida: %v", err)
	}
	// Alfa (1) completa: formulario, capacitada y con un comprobante.
	if _, err := svc.SaveProfile(1, TenantProfileInput{FormReceived: true, TrainingStatus: "done"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.db.Create(&database.SaasElectronicDocumentUsage{TenantID: 1, DocumentType: "01", DocumentID: 1}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveProfile(2, TenantProfileInput{TrainingStatus: "scheduled", TrainingAt: "2027-01-05T15:00"}); err != nil {
		t.Fatal(err)
	}
	all := names(TenantListParams{})
	pending := names(TenantListParams{Onboarding: "any"})
	if strings.Contains(pending, "Alfa") || !strings.Contains(all, "Alfa") || !strings.Contains(pending, "Beta") {
		t.Errorf("pendientes: %s (todas: %s)", pending, all)
	}
	if got := names(TenantListParams{Training: "scheduled", Sort: "training"}); got != "Beta" {
		t.Errorf("agenda: %s", got)
	}
	if got := names(TenantListParams{Training: "pending"}); strings.Contains(got, "Alfa") || strings.Contains(got, "Beta") || got == "" {
		t.Errorf("sin capacitar (incluye sin ficha): %s", got)
	}
	emitted, err := svc.EmittedTenantIDs([]uint{1, 2, 3})
	if err != nil || len(emitted) != 1 || !emitted[1] {
		t.Errorf("emitieron: %v %v", emitted, err)
	}
}
