package tenantmigrations

import (
	"fmt"
	"testing"

	"tukifac/pkg/database"
	"tukifac/pkg/restaurantperm"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestV213RestaurantRolesSeed_idempotentAndKeepsExistingRoles(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&database.TenantRole{}, &database.TenantPermission{}, &database.TenantRolePermission{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&database.TenantRole{Name: "Administrador"})
	for i := 0; i < 2; i++ {
		if err := (V213RestaurantRolesSeed{}).Up(db); err != nil {
			t.Fatalf("pasada %d: %v", i, err)
		}
	}
	var roles, perms, erpRoles int64
	db.Model(&database.TenantRole{}).Where("product = ?", "tukichef").Count(&roles)
	db.Model(&database.TenantPermission{}).Where("product = ?", "tukichef").Count(&perms)
	db.Model(&database.TenantRole{}).Where("product = ?", "tukifac").Count(&erpRoles)
	if int(roles) != len(restaurantperm.SystemRoles) || int(perms) != len(restaurantperm.Catalog) || erpRoles != 1 {
		t.Errorf("roles=%d perms=%d erp=%d", roles, perms, erpRoles)
	}
}
