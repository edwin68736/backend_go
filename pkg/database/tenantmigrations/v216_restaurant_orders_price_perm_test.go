package tenantmigrations

import (
	"fmt"
	"testing"

	"tukifac/pkg/database"
	"tukifac/pkg/restaurantperm"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// V216 da o.pr a los roles que ya podían vender (sistema admin/supervisor/cajero y cualquier rol propio con
// POS o cobro) y no a los demás (mozo, cocina); una segunda pasada no duplica nada.
func TestV216OrdersPricePerm_grantsSellersOnly(t *testing.T) {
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
	var p database.TenantPermission
	db.Where("module = ? AND action = ?", "rest_orders", "price").First(&p)
	// Estado previo a V216: ningún rol tiene o.pr.
	db.Where("permission_id = ?", p.ID).Delete(&database.TenantRolePermission{})

	permID := func(module, action string) uint {
		var x database.TenantPermission
		db.Where("module = ? AND action = ? AND product = ?", module, action, database.ProductTukichef).First(&x)
		return x.ID
	}
	custom := func(name string, perms ...uint) {
		r := database.TenantRole{Name: name, Product: database.ProductTukichef, BaseType: "cashier"}
		db.Create(&r)
		for _, id := range perms {
			db.Create(&database.TenantRolePermission{RoleID: r.ID, PermissionID: id})
		}
	}
	custom("Caja propia", permID("rest_pos", "use"))
	custom("Solo mesas", permID("rest_tables", "view"))

	for i := 0; i < 2; i++ {
		if err := (V216RestaurantOrdersPricePerm{}).Up(db); err != nil {
			t.Fatalf("pasada %d: %v", i, err)
		}
	}
	count := func(role string) int64 {
		var n int64
		db.Table("tenant_role_permissions").
			Joins("JOIN tenant_roles ON tenant_roles.id = tenant_role_permissions.role_id").
			Where("tenant_roles.name = ? AND tenant_role_permissions.permission_id = ?", role, p.ID).Count(&n)
		return n
	}
	for _, r := range []string{"Admin restaurante", "Supervisor de sala", "Cajero de restaurante", "Caja propia"} {
		if count(r) != 1 {
			t.Errorf("%s debe tener o.pr una sola vez, tiene %d", r, count(r))
		}
	}
	for _, r := range []string{"Mozo", "Cocina", "Solo mesas"} {
		if count(r) != 0 {
			t.Errorf("%s no debe tener o.pr", r)
		}
	}
}

func TestOrdersPriceDefaults(t *testing.T) {
	has := func(et string) bool {
		for _, k := range restaurantperm.EmployeeTypeToKeys(et, restaurantperm.StaffFlags{}) {
			if k == restaurantperm.OrdersPrice {
				return true
			}
		}
		return false
	}
	for _, et := range []string{"admin", "supervisor", "cashier", "vendedor"} {
		if !has(et) {
			t.Errorf("%s debe tener o.pr por defecto", et)
		}
	}
	for _, et := range []string{"waiter", "cook", "driver"} {
		if has(et) {
			t.Errorf("%s no debe tener o.pr por defecto", et)
		}
	}
}
