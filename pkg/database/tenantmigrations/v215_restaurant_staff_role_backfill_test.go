package tenantmigrations

import (
	"fmt"
	"testing"

	"tukifac/pkg/database"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestV215StaffRoleBackfill_runsAndIsIdempotent(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&database.TenantRole{}, &database.TenantPermission{}, &database.TenantRolePermission{},
		&database.TenantRestaurantStaff{}, &database.TenantRestaurantSetting{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&database.TenantRestaurantStaff{UserID: 1, EmployeeType: "waiter", IsActive: true})
	for i := 0; i < 2; i++ {
		if err := (V215RestaurantStaffRoleBackfill{}).Up(db); err != nil {
			t.Fatalf("pasada %d: %v", i, err)
		}
	}
	var n int64
	db.Model(&database.TenantRestaurantStaff{}).Where("role_id IS NULL").Count(&n)
	if n != 0 {
		t.Errorf("quedaron %d personas sin rol", n)
	}
}
