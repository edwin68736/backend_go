package staff

import (
	"fmt"
	"testing"

	"tukifac/pkg/database"
	"tukifac/pkg/restaurantperm"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestBackfillStaffRoles_keepsEffectivePermissions(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&database.TenantRole{}, &database.TenantPermission{}, &database.TenantRolePermission{}, &database.TenantRestaurantStaff{}); err != nil {
		t.Fatal(err)
	}
	mk := func(uid uint, et string, charge, active bool) {
		st := database.TenantRestaurantStaff{UserID: uid, EmployeeType: et, CanCharge: charge, IsActive: true}
		if err := db.Create(&st).Error; err != nil {
			t.Fatal(err)
		}
		if !active {
			db.Model(&st).UpdateColumn("is_active", false)
		}
	}
	mk(1, "admin", true, true)
	mk(2, "supervisor", false, true)
	mk(3, "cashier", true, true)
	mk(4, "cashier", false, true) // sin cobrar: ningún rol de sistema lo iguala
	mk(5, "cashier", false, true)
	mk(6, "waiter", false, true)
	mk(7, "cook", false, true)
	mk(8, "driver", false, true)
	mk(9, "vendedor", true, true) // tipo legado
	mk(10, "waiter", false, false) // inactivo
	mk(11, "desconocido", false, true)

	svc := New(db)
	// Permisos de la plantilla heredada (tipo + flags) antes de asignar roles.
	before := map[uint]string{}
	for uid := uint(1); uid <= 9; uid++ {
		var st database.TenantRestaurantStaff
		db.Where("user_id = ?", uid).First(&st)
		before[uid] = keySetID(restaurantperm.EmployeeTypeToKeys(normalizeEmployeeType(st.EmployeeType), restaurantperm.StaffFlags{CanCharge: st.CanCharge}))
	}

	for pass := 0; pass < 2; pass++ {
		res, err := BackfillStaffRoles(db)
		if err != nil {
			t.Fatalf("pasada %d: %v", pass, err)
		}
		if pass == 0 && (res.Assigned != 10 || res.DerivedRoles != 1 || res.Skipped != 1) {
			t.Errorf("resultado inesperado: %+v", res)
		}
		if pass == 1 && res.Assigned != 0 {
			t.Errorf("la segunda pasada no debe asignar nada: %+v", res)
		}
	}

	for uid := uint(1); uid <= 9; uid++ {
		k, _ := svc.computePermissionKeys(uid)
		if keySetID(k) != before[uid] {
			t.Errorf("persona %d: permisos cambiaron", uid)
		}
	}
	var s4, s5, s11, s10 database.TenantRestaurantStaff
	db.Where("user_id = 4").First(&s4)
	db.Where("user_id = 5").First(&s5)
	db.Where("user_id = 10").First(&s10)
	db.Where("user_id = 11").First(&s11)
	if s4.RoleID == nil || s5.RoleID == nil || *s4.RoleID != *s5.RoleID {
		t.Fatalf("los cajeros sin cobro deben compartir un rol propio: %v %v", s4.RoleID, s5.RoleID)
	}
	if s10.RoleID == nil {
		t.Error("el personal inactivo también recibe rol")
	}
	if s11.RoleID != nil {
		t.Error("el tipo desconocido se deja sin rol")
	}
	keys, _ := svc.roleKeys(*s4.RoleID)
	for _, k := range keys {
		if k == restaurantperm.OrdersCharge {
			t.Error("el rol derivado no debe poder cobrar")
		}
	}
	var role database.TenantRole
	db.First(&role, *s4.RoleID)
	if role.IsSystem {
		t.Error("el rol derivado no es de sistema")
	}
	// El tipo y los flags no se tocan.
	var s9 database.TenantRestaurantStaff
	db.Where("user_id = 9").First(&s9)
	if s9.EmployeeType != "vendedor" || !s9.CanCharge {
		t.Errorf("no debe cambiar employee_type ni flags: %+v", s9)
	}
}
