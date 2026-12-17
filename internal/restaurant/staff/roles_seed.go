package staff

import (
	"fmt"

	"tukifac/pkg/database"
	"tukifac/pkg/restaurantperm"

	"gorm.io/gorm"
)

// SeedRestaurantRoles asegura el catálogo de permisos de Tukichef (product='tukichef') y los roles
// de sistema con las mismas plantillas que EmployeeTypeToKeys. Idempotente: no toca los permisos de
// un rol de sistema que ya existe (aunque se hayan cambiado a mano).
func SeedRestaurantRoles(db *gorm.DB) error {
	idByKey := make(map[string]uint, len(restaurantperm.Catalog))
	for _, e := range restaurantperm.Catalog {
		var p database.TenantPermission
		err := db.Where(&database.TenantPermission{Module: e.Module, Action: e.Action, Product: database.ProductTukichef}).
			Attrs(database.TenantPermission{Label: e.Label}).FirstOrCreate(&p).Error
		if err != nil {
			return fmt.Errorf("permiso %s.%s: %w", e.Module, e.Action, err)
		}
		idByKey[e.Key] = p.ID
	}
	for _, sr := range restaurantperm.SystemRoles {
		var role database.TenantRole
		err := db.Where("name = ? AND product = ?", sr.Name, database.ProductTukichef).First(&role).Error
		if err == nil {
			continue
		}
		if err != gorm.ErrRecordNotFound {
			return err
		}
		role = database.TenantRole{Name: sr.Name, Description: sr.Description, IsSystem: true, Product: database.ProductTukichef, BaseType: sr.BaseType}
		if err := db.Create(&role).Error; err != nil {
			return fmt.Errorf("rol %s: %w", sr.Name, err)
		}
		for _, k := range restaurantperm.SystemRoleKeys(sr.BaseType) {
			if id, ok := idByKey[k]; ok {
				if err := db.Create(&database.TenantRolePermission{RoleID: role.ID, PermissionID: id}).Error; err != nil {
					return err
				}
			}
		}
	}
	return nil
}
