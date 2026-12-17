package tenantmigrations

import (
	"fmt"

	"tukifac/internal/restaurant/staff"

	"gorm.io/gorm"
)

type v213Role struct {
	BaseType string `gorm:"column:base_type;size:30"`
}

func (v213Role) TableName() string { return "tenant_roles" }

// V213RestaurantRolesSeed (Fase 2 de la separación Tukifac/Tukichef): agrega tenant_roles.base_type y
// siembra el catálogo de permisos de Tukichef y sus 6 roles de sistema. No cambia a ningún usuario:
// tenant_restaurant_staff.role_id sigue NULL (plantilla actual). Idempotente. Requiere V212.
type V213RestaurantRolesSeed struct{}

func (V213RestaurantRolesSeed) Version() int { return 213 }
func (V213RestaurantRolesSeed) Name() string { return "restaurant_roles_seed" }

func (V213RestaurantRolesSeed) Up(db *gorm.DB) error {
	mig := db.Migrator()
	if !mig.HasTable("tenant_roles") || !mig.HasTable("tenant_permissions") || !mig.HasTable("tenant_role_permissions") {
		return nil
	}
	if !mig.HasColumn(&v213Role{}, "base_type") {
		if err := mig.AddColumn(&v213Role{}, "BaseType"); err != nil {
			return fmt.Errorf("add tenant_roles.base_type: %w", err)
		}
	}
	return staff.SeedRestaurantRoles(db)
}
