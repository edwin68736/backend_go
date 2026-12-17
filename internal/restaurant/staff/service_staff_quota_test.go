package staff

import (
	"errors"
	"testing"

	"tukifac/pkg/database"
	"tukifac/pkg/saas"
)

func setPlan(t *testing.T, maxUsers, maxStaff int) {
	t.Helper()
	if err := database.CentralDB.Model(&database.SaasPlan{}).Where("1 = 1").
		Updates(map[string]interface{}{"max_users": maxUsers, "max_staff": maxStaff}).Error; err != nil {
		t.Fatal(err)
	}
}

func makeStaff(t *testing.T, svc *Service, email, pin string) error {
	in := staffInput(email)
	in.Pin = pin
	_, err := svc.CreateStaffUser(in)
	return err
}

// MaxStaff=0 conserva el comportamiento histórico: el personal comparte el tope de usuarios.
func TestStaffQuota_zeroSharesUserLimit(t *testing.T) {
	db := setupStaffQuotaDB(t, 2)
	setPlan(t, 2, 0)
	svc := New(db).WithTenant(staffQuotaTenantID)
	if err := makeStaff(t, svc, "a@t.com", "1234"); err != nil {
		t.Fatal(err)
	}
	var q *saas.QuotaError
	if err := makeStaff(t, svc, "b@t.com", "5678"); !errors.As(err, &q) {
		t.Fatalf("debe bloquear por tope compartido: %v", err)
	}
}

// Con tope propio: el personal no ocupa cupo de usuarios y se limita por MaxStaff.
func TestStaffQuota_ownLimit(t *testing.T) {
	db := setupStaffQuotaDB(t, 1)
	db.Create(&database.TenantRole{Name: "Administrador"}) // id 1: rol ERP del dueño (el rol operativo queda con otro id)
	setPlan(t, 1, 2) // 1 usuario ERP (el dueño) + 2 de personal
	svc := New(db).WithTenant(staffQuotaTenantID)
	for i, pin := range []string{"1234", "5678"} {
		if err := makeStaff(t, svc, "s"+string(rune('a'+i))+"@t.com", pin); err != nil {
			t.Fatalf("personal %d: %v", i, err)
		}
	}
	var q *saas.QuotaError
	if err := makeStaff(t, svc, "sz@t.com", "9012"); !errors.As(err, &q) || q.Resource != saas.QuotaStaff {
		t.Fatalf("debe bloquear al tercero por MaxStaff: %v", err)
	}
	limits := saas.TenantPlanLimits(staffQuotaTenantID)
	if n := saas.SeatUsersFor(db, limits); n != 1 {
		t.Errorf("usuarios ERP contados = %d, quería 1", n)
	}
	if n := saas.CountStaffSeats(db); n != 2 {
		t.Errorf("personal contado = %d, quería 2", n)
	}
}

func TestStaffQuota_unlimited(t *testing.T) {
	db := setupStaffQuotaDB(t, 1)
	setPlan(t, 1, -1)
	svc := New(db).WithTenant(staffQuotaTenantID)
	for i, pin := range []string{"1234", "5678", "9012", "3456"} {
		if err := makeStaff(t, svc, "u"+string(rune('a'+i))+"@t.com", pin); err != nil {
			t.Fatalf("ilimitado: %v", err)
		}
	}
}
