package staff

import (
	"sort"
	"testing"

	"tukifac/internal/users/service"
	"tukifac/pkg/database"
	"tukifac/pkg/restaurantperm"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func rolesDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&database.TenantUser{}, &database.TenantRole{}, &database.TenantPermission{}, &database.TenantRolePermission{},
		&database.TenantBranch{}, &database.TenantUserBranch{}, &database.TenantRestaurantStaff{}, &database.TenantRestaurantSetting{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&database.TenantBranch{Name: "Principal", IsMain: true, Active: true})
	db.Create(&database.TenantRole{Name: "Administrador"})
	db.Create(&database.TenantPermission{Module: "sales", Action: "view", Label: "Ver ventas"})
	return db
}

func sorted(s []string) []string { c := append([]string{}, s...); sort.Strings(c); return c }

// Los roles de sistema reproducen exactamente las plantillas por tipo de empleado.
func TestSystemRoles_matchEmployeeTypeTemplates(t *testing.T) {
	db := rolesDB(t)
	items, err := New(db).ListRoles()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != len(restaurantperm.SystemRoles) {
		t.Fatalf("roles de sistema: %d", len(items))
	}
	for _, it := range items {
		want := sorted(restaurantperm.SystemRoleKeys(it.BaseType))
		if got := sorted(it.Permissions); len(got) != len(want) || (len(got) > 0 && got[0] != want[0]) {
			t.Errorf("%s: got %v want %v", it.Name, got, want)
		}
		if !it.IsSystem {
			t.Errorf("%s debe ser de sistema", it.Name)
		}
	}
}

// Sin role_id manda la plantilla (compat); con role_id mandan los permisos del rol; si el rol se rompe, vuelve a la plantilla.
func TestResolve_roleOverridesTemplate_andFallsBack(t *testing.T) {
	db := rolesDB(t)
	svc := New(db)
	u := database.TenantUser{Name: "Ana", Email: "a@t.com", RoleID: 1, Active: true}
	db.Create(&u)
	if err := svc.UpsertStaffForUser(u.ID, "cashier", "4821", UpsertFlags{CanCharge: true}); err != nil {
		t.Fatal(err)
	}
	tpl, _ := svc.computePermissionKeys(u.ID)
	if len(tpl) == 0 {
		t.Fatal("plantilla vacía")
	}
	role, err := svc.CreateRole("Cajero sin anular", "", "cashier", []string{restaurantperm.POSUse, restaurantperm.OrdersCharge})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.AssignRole(u.ID, role.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := svc.computePermissionKeys(u.ID)
	if g := sorted(got); len(g) != 2 {
		t.Fatalf("con rol: %v", g)
	}
	// Rol borrado a mano → no queda sin acceso.
	db.Exec("DELETE FROM tenant_roles WHERE id = ?", role.ID)
	got, _ = svc.computePermissionKeys(u.ID)
	if len(got) != len(tpl) {
		t.Fatalf("fallback a plantilla: %v vs %v", got, tpl)
	}
}

func TestRoles_customCRUDRules(t *testing.T) {
	db := rolesDB(t)
	svc := New(db)
	if _, err := svc.CreateRole("X", "", "admin", nil); err != ErrRoleBaseType {
		t.Errorf("admin no permitido como base: %v", err)
	}
	if _, err := svc.CreateRole("X", "", "cook", []string{"zzz"}); err == nil {
		t.Error("permiso desconocido debe fallar")
	}
	r, err := svc.CreateRole("Cocina plus", "", "cook", []string{restaurantperm.KitchenView})
	if err != nil {
		t.Fatal(err)
	}
	items, _ := svc.ListRoles()
	var sys uint
	for _, it := range items {
		if it.IsSystem {
			sys = it.ID
		}
	}
	if _, err := svc.UpdateRole(sys, "n", "", "cook", nil); err != ErrRoleSystem {
		t.Errorf("sistema no editable: %v", err)
	}
	if err := svc.DeleteRole(sys); err != ErrRoleSystem {
		t.Errorf("sistema no borrable: %v", err)
	}
	u := database.TenantUser{Name: "Pepe", Email: "p@t.com", RoleID: 1, Active: true}
	db.Create(&u)
	_ = svc.UpsertStaffForUser(u.ID, "cook", "5932", UpsertFlags{})
	_ = svc.AssignRole(u.ID, r.ID)
	if err := svc.DeleteRole(r.ID); err != ErrRoleInUse {
		t.Errorf("en uso: %v", err)
	}
	// Cambiar el tipo por la vía clásica suelta el rol.
	_ = svc.UpsertStaffForUser(u.ID, "waiter", "", UpsertFlags{})
	var st database.TenantRestaurantStaff
	db.Where("user_id = ?", u.ID).First(&st)
	if st.RoleID != nil {
		t.Error("role_id debe quedar NULL al cambiar el tipo")
	}
	if err := svc.DeleteRole(r.ID); err != nil {
		t.Errorf("sin uso se borra: %v", err)
	}
}

// El ERP no ve ni toca roles/permisos de Tukichef, salvo el rol operativo que ya veía.
func TestERPRoleService_isolatedFromTukichef(t *testing.T) {
	db := rolesDB(t)
	svc := New(db)
	r, _ := svc.CreateRole("Mozo plus", "", "waiter", []string{restaurantperm.TablesView})
	db.Create(&database.TenantRole{Name: "Operativo Restaurante", IsSystem: true, Product: database.ProductTukichef})
	erp := service.NewRoleService(db)
	roles, _ := erp.List()
	for _, ro := range roles {
		if ro.Product == database.ProductTukichef && ro.Name != "Operativo Restaurante" {
			t.Errorf("ERP ve rol Tukichef %q", ro.Name)
		}
	}
	perms, _ := erp.AllPermissions()
	for _, p := range perms {
		if p.Product != database.ProductTukifac {
			t.Errorf("ERP ve permiso %s.%s", p.Module, p.Action)
		}
	}
	if _, err := erp.GetByID(r.ID); err == nil {
		t.Error("GetByID no debe devolver rol Tukichef")
	}
	if err := erp.Delete(r.ID); err == nil {
		t.Error("ERP no debe borrar rol Tukichef")
	}
}
