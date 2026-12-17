package tenantmigrations

import (
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestV212RoleProductScope(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE tenant_roles (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT)`,
		`CREATE TABLE tenant_permissions (id INTEGER PRIMARY KEY AUTOINCREMENT, module TEXT, action TEXT)`,
		`CREATE TABLE tenant_restaurant_staff (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER, employee_type TEXT)`,
		`INSERT INTO tenant_roles (name) VALUES ('Administrador'), ('Operativo Restaurante'), ('Vendedor')`,
		`INSERT INTO tenant_permissions (module, action) VALUES ('sales','view')`,
		`INSERT INTO tenant_restaurant_staff (user_id, employee_type) VALUES (1,'cashier')`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := (V212RoleProductScope{}).Up(db); err != nil {
			t.Fatalf("pasada %d: %v", i, err)
		}
	}
	got := map[string]string{}
	rows, _ := db.Raw(`SELECT name, product FROM tenant_roles`).Rows()
	for rows.Next() {
		var n, p string
		rows.Scan(&n, &p)
		got[n] = p
	}
	rows.Close()
	if got["Administrador"] != "tukifac" || got["Vendedor"] != "tukifac" || got["Operativo Restaurante"] != "tukichef" {
		t.Errorf("productos de roles: %v", got)
	}
	var pp string
	db.Raw(`SELECT product FROM tenant_permissions WHERE id=1`).Row().Scan(&pp)
	if pp != "tukifac" {
		t.Errorf("permiso existente debe quedar tukifac, got %q", pp)
	}
	var rid *uint
	db.Raw(`SELECT role_id FROM tenant_restaurant_staff WHERE id=1`).Row().Scan(&rid)
	if rid != nil {
		t.Errorf("role_id debe ser NULL (plantilla actual), got %v", *rid)
	}
}
