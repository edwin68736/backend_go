package tenantmigrations

import (
	"tukifac/internal/restaurant/staff"

	"gorm.io/gorm"
)

// V215RestaurantStaffRoleBackfill (Fase 2 de la unificación de roles de Tukichef): asigna role_id a todo
// el personal que seguía con la plantilla por tipo, sin cambiar sus permisos (ver staff.BackfillStaffRoles).
// Idempotente. Requiere V212–V214. El servidor con la lectura por rol debe desplegarse antes que los frontends.
type V215RestaurantStaffRoleBackfill struct{}

func (V215RestaurantStaffRoleBackfill) Version() int { return 215 }
func (V215RestaurantStaffRoleBackfill) Name() string { return "restaurant_staff_role_backfill" }

func (V215RestaurantStaffRoleBackfill) Up(db *gorm.DB) error {
	mig := db.Migrator()
	for _, t := range []string{"tenant_restaurant_staff", "tenant_roles", "tenant_permissions", "tenant_role_permissions"} {
		if !mig.HasTable(t) {
			return nil
		}
	}
	res, err := staff.BackfillStaffRoles(db)
	if err != nil {
		return err
	}
	if res.Assigned > 0 {
		return staff.New(db).BumpPermCacheVersion()
	}
	return nil
}
