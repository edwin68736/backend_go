package service

import (
	"errors"
	"testing"

	"tukifac/pkg/database"
)

func setupProspects(t *testing.T) *ProspectService {
	t.Helper()
	tenants := setupTenantListDB(t)
	if err := tenants.db.AutoMigrate(&database.SaasProspect{}, &database.SuperAdminUser{}); err != nil {
		t.Fatal(err)
	}
	if err := tenants.db.Create(&database.SuperAdminUser{ID: 7, Name: "Vendedor Uno", Email: "g@x.pe", Password: "x"}).Error; err != nil {
		t.Fatal(err)
	}
	return &ProspectService{db: tenants.db, tenants: tenants}
}

var (
	seller = ProspectActor{ID: 7, Email: "g@x.pe"}
	admin  = ProspectActor{ID: 1, Email: "admin@x.pe", Admin: true}
)

func validProspect() ProspectInput {
	return ProspectInput{BusinessName: " Demo SAC ", Phone: "900000123", Rubro: "general", PlanID: 1, Months: 6}
}

func TestProspectCreateAndEdit(t *testing.T) {
	svc := setupProspects(t)
	for name, mutate := range map[string]func(*ProspectInput){
		"sin empresa":       func(in *ProspectInput) { in.BusinessName = "  " },
		"sin celular":       func(in *ProspectInput) { in.Phone = "" },
		"rubro desconocido": func(in *ProspectInput) { in.Rubro = "hotel" },
		"ciclo desconocido": func(in *ProspectInput) { in.Months = 2 },
		"plan inexistente":  func(in *ProspectInput) { in.PlanID = 99 },
		"pago desconocido":  func(in *ProspectInput) { in.PaymentStatus = "cobrado" },
	} {
		in := validProspect()
		mutate(&in)
		if _, err := svc.Create(in, seller); !errors.Is(err, ErrProfileInput) {
			t.Errorf("%s: debió rechazar, err=%v", name, err)
		}
	}

	in := validProspect()
	in.SellerName, in.DepositAmount = "Otra persona", 30
	p, err := svc.Create(in, seller)
	if err != nil {
		t.Fatal(err)
	}
	// El vendedor es quien registra; el monto solo vale con «adelanto».
	if p.SellerName != "Vendedor Uno" || p.BusinessName != "Demo SAC" || p.PlanName != "Basico" || p.DepositAmount != 0 ||
		p.PaymentStatus != "pending" || p.FormStatus != "pending" || p.Status != database.ProspectPending || p.RegisteredOn == "" {
		t.Fatalf("prospecto: %+v", p)
	}

	in.PaymentStatus = "deposit"
	p, err = svc.Update(p.ID, in, seller)
	if err != nil || p.SellerName != "Vendedor Uno" || p.DepositAmount != 30 {
		t.Fatalf("editar como vendedor: %v %+v", err, p)
	}
	if p, err = svc.Update(p.ID, in, admin); err != nil || p.SellerName != "Otra persona" {
		t.Fatalf("el administrador sí cambia el vendedor: %v %+v", err, p)
	}

	dups, err := svc.Duplicates("", "900000123", 0)
	if err != nil || len(dups) != 1 || dups[0].Kind != "prospect" {
		t.Fatalf("duplicado por celular: %v %+v", err, dups)
	}
	if dups, _ = svc.Duplicates("", "900000123", p.ID); len(dups) != 0 {
		t.Fatalf("no se avisa de sí mismo: %+v", dups)
	}
	// Alfa es una empresa con RUC "1".
	if dups, _ = svc.Duplicates("1", "", 0); len(dups) != 1 || dups[0].Kind != "tenant" {
		t.Fatalf("duplicado con una empresa: %+v", dups)
	}
}

func TestProspectDiscardRestoreAndList(t *testing.T) {
	svc := setupProspects(t)
	p, err := svc.Create(validProspect(), seller)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Discard(p.ID, " "); !errors.Is(err, ErrProfileInput) {
		t.Fatalf("descartar sin motivo: %v", err)
	}
	if err := svc.Discard(p.ID, "Precio"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Update(p.ID, validProspect(), seller); !errors.Is(err, ErrProspectState) {
		t.Fatalf("un descartado no se edita: %v", err)
	}
	rows, total, counts, err := svc.List(ProspectListParams{Status: "pending", Page: 1, PerPage: 50})
	if err != nil || total != 0 || len(rows) != 0 || counts["discarded"] != 1 {
		t.Fatalf("lista: %v %d %+v", err, total, counts)
	}
	if err := svc.Restore(p.ID); err != nil {
		t.Fatal(err)
	}
	rows, total, _, _ = svc.List(ProspectListParams{Status: "pending", Query: "demo", Seller: "Vendedor Uno", Page: 1, PerPage: 50})
	if total != 1 || rows[0].DiscardReason != "" {
		t.Fatalf("restaurado: %d %+v", total, rows)
	}
}

func TestProspectActivate(t *testing.T) {
	svc := setupProspects(t)
	in := validProspect()
	in.PaymentStatus, in.FormStatus = "received", "received"
	p, err := svc.Create(in, seller)
	if err != nil {
		t.Fatal(err)
	}

	svc.createTenant = func(CreateTenantInput) (*database.Tenant, error) { return nil, errors.New("RUC repetido") }
	if _, err := svc.Activate(p.ID, ActivateInput{}, admin); err == nil {
		t.Fatal("debió fallar")
	}
	if got, _ := svc.Get(p.ID); got.Status != database.ProspectPending || got.TenantID != nil {
		t.Fatalf("si falla el alta sigue pendiente: %+v", got)
	}

	calls := 0
	svc.createTenant = func(CreateTenantInput) (*database.Tenant, error) {
		calls++
		// Mientras se crea, un segundo intento no puede entrar.
		if _, err := svc.Activate(p.ID, ActivateInput{}, admin); !errors.Is(err, ErrProspectState) {
			t.Errorf("doble activación: %v", err)
		}
		tn := &database.Tenant{ID: 50, Name: "Demo", Slug: "demo", DBName: "demo", RUC: "50", Rubro: "gastronomico"}
		return tn, svc.db.Create(tn).Error
	}
	// Se activa con otro rubro: lo captado no cambia.
	tn, err := svc.Activate(p.ID, ActivateInput{Tenant: CreateTenantInput{Rubro: "gastronomico"}, Channel: "Tukifac"}, admin)
	if err != nil || tn.ID != 50 || calls != 1 {
		t.Fatalf("activar: %v %+v %d", err, tn, calls)
	}
	got, _ := svc.Get(p.ID)
	if got.Status != database.ProspectActivated || got.TenantID == nil || *got.TenantID != 50 || got.Rubro != "general" ||
		got.Months != 6 || got.ActivatedBy != "admin@x.pe" || got.ActivatedAt == nil {
		t.Fatalf("activado: %+v", got)
	}
	profile, _, _ := svc.tenants.GetProfile(50)
	if profile.Seller != "Vendedor Uno" || profile.Channel != "Tukifac" || profile.ContactPhone != "900000123" ||
		!profile.FormReceived || !profile.DepositReceived {
		t.Fatalf("ficha de la empresa: %+v", profile)
	}
	if _, err := svc.Update(p.ID, validProspect(), admin); !errors.Is(err, ErrProspectState) {
		t.Fatalf("activado queda como historial: %v", err)
	}
	if _, err := svc.Activate(p.ID, ActivateInput{}, admin); !errors.Is(err, ErrProspectState) {
		t.Fatalf("no se activa dos veces: %v", err)
	}
}
