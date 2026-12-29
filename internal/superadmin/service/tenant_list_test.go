package service

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"tukifac/pkg/database"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupTenantListDB(t *testing.T) *TenantService {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&database.Tenant{}, &database.SaasPlan{}, &database.SaasSubscription{}, &database.SaasTenantProfile{}, &database.SaasTenantNote{},
		&database.SaasElectronicDocumentUsage{}, &database.TenantFiscalDaily{}); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"Basico", "Zeta"} {
		if err := db.Create(&database.SaasPlan{ID: uint(i + 1), Name: name}).Error; err != nil {
			t.Fatal(err)
		}
	}
	day := func(d int) time.Time { return time.Date(2026, 1, d, 12, 0, 0, 0, time.Local) }
	for i, name := range []string{"Alfa", "Beta", "Gamma"} {
		id := uint(i + 1)
		tn := database.Tenant{ID: id, Name: name, Slug: strings.ToLower(name), DBName: name, RUC: fmt.Sprint(id), Status: "active", CreatedAt: day(i + 1)}
		if name == "Beta" {
			tn.Phone, tn.Status = "999", "suspended"
		}
		if err := db.Create(&tn).Error; err != nil {
			t.Fatal(err)
		}
	}
	sub := func(tenant, plan uint, end int, status string, created int) {
		if err := db.Create(&database.SaasSubscription{TenantID: tenant, PlanID: plan, BilledMonths: int(plan), Status: status,
			StartDate: day(1), EndDate: day(end), CreatedAt: day(created)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	// Alfa: la vigente es la segunda (vence el 20); la cancelada posterior no cuenta.
	sub(1, 2, 5, "expired", 1)
	sub(1, 1, 20, "active", 2)
	sub(1, 2, 28, "cancelled", 3)
	// Beta vence antes. Gamma no tiene suscripción.
	sub(2, 2, 10, "active", 1)
	return &TenantService{db: db}
}

func TestTenantListSortAndFilters(t *testing.T) {
	svc := setupTenantListDB(t)
	cases := []struct {
		label string
		p     TenantListParams
		want  string
	}{
		{"por defecto, más reciente primero", TenantListParams{}, "Gamma,Beta,Alfa"},
		{"sort desconocido no llega al SQL", TenantListParams{Sort: "name; DROP TABLE tenants", Dir: "x"}, "Gamma,Beta,Alfa"},
		{"nombre desc", TenantListParams{Sort: "name", Dir: "desc"}, "Gamma,Beta,Alfa"},
		{"vencimiento, sin suscripción al final", TenantListParams{Sort: "end_date"}, "Beta,Alfa,Gamma"},
		{"vencimiento desc, sin suscripción al final", TenantListParams{Sort: "end_date", Dir: "desc"}, "Alfa,Beta,Gamma"},
		{"plan de la vigente", TenantListParams{Sort: "plan"}, "Alfa,Beta,Gamma"},
		{"filtro plan ignora históricas y canceladas", TenantListParams{PlanID: 2}, "Beta"},
		{"filtro ciclo", TenantListParams{BilledMonths: 1}, "Alfa"},
		{"vence entre, fin inclusive", TenantListParams{EndFrom: "2026-01-11", EndTo: "2026-01-20"}, "Alfa"},
		{"suspendidas", TenantListParams{Status: "suspended"}, "Beta"},
		{"sin celular", TenantListParams{NoPhone: true}, "Gamma,Alfa"},
		{"búsqueda por celular", TenantListParams{Query: "999"}, "Beta"},
	}
	for _, c := range cases {
		rows, total, err := svc.List(c.p)
		if err != nil {
			t.Fatalf("%s: %v", c.label, err)
		}
		names := make([]string, 0, len(rows))
		for _, r := range rows {
			names = append(names, r.Name)
		}
		if got := strings.Join(names, ","); got != c.want || int(total) != len(rows) {
			t.Errorf("%s: %s (total %d), want %s", c.label, got, total, c.want)
		}
		for _, r := range rows {
			if r.ID == 0 || r.Slug == "" {
				t.Errorf("%s: fila sin datos de la empresa: %+v", c.label, r)
			}
		}
	}
}
