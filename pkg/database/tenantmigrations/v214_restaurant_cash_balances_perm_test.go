package tenantmigrations

import (
	"fmt"
	"testing"

	"tukifac/pkg/database"
	"tukifac/pkg/restaurantperm"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// Un tenant que ya aplicó V213 con el catálogo anterior (sin c.b) recibe el permiso en «Admin restaurante»
// y no en «Supervisor de sala»; una segunda pasada no duplica nada.
func TestV214CashBalancesPerm_addsToAdminOnly(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&database.TenantRole{}, &database.TenantPermission{}, &database.TenantRolePermission{}, &database.TenantRestaurantSetting{}); err != nil {
		t.Fatal(err)
	}
	if err := (V213RestaurantRolesSeed{}).Up(db); err != nil {
		t.Fatal(err)
	}
	// Simula el estado previo a V214: quita c.b de todos los roles.
	var p database.TenantPermission
	db.Where("module = ? AND action = ?", "rest_cash", "balances").First(&p)
	db.Where("permission_id = ?", p.ID).Delete(&database.TenantRolePermission{})
	for i := 0; i < 2; i++ {
		if err := (V214RestaurantCashBalancesPerm{}).Up(db); err != nil {
			t.Fatalf("pasada %d: %v", i, err)
		}
	}
	has := func(role string) int64 {
		var n int64
		db.Table("tenant_role_permissions").
			Joins("JOIN tenant_roles ON tenant_roles.id = tenant_role_permissions.role_id").
			Where("tenant_roles.name = ? AND tenant_role_permissions.permission_id = ?", role, p.ID).Count(&n)
		return n
	}
	if has("Admin restaurante") != 1 {
		t.Errorf("Admin restaurante debe tener c.b una sola vez, tiene %d", has("Admin restaurante"))
	}
	if has("Supervisor de sala") != 0 || has("Cajero de restaurante") != 0 {
		t.Errorf("solo el administrador debe tener c.b")
	}
}

func TestSupervisorTemplateHasNoCashBalances(t *testing.T) {
	for _, k := range restaurantperm.EmployeeTypeToKeys("supervisor", restaurantperm.StaffFlags{}) {
		if k == restaurantperm.CashBalances {
			t.Fatal("el supervisor no debe tener c.b")
		}
	}
	found := false
	for _, k := range restaurantperm.EmployeeTypeToKeys("admin", restaurantperm.StaffFlags{}) {
		found = found || k == restaurantperm.CashBalances
	}
	if !found {
		t.Fatal("el administrador debe tener c.b")
	}
}
