package tenantmigrations

import (
	"tukifac/internal/restaurant/staff"
	"tukifac/pkg/database"

	"gorm.io/gorm"
)

// V214RestaurantCashBalancesPerm (Fase 1 de la unificación de roles de Tukichef): agrega el permiso
// fino c.b (ver saldos de cuentas y billeteras), que antes era un atajo por tipo «admin», y lo da al
// rol de sistema «Admin restaurante» de los tenants que ya habían sembrado los roles (V213). No toca a
// ninguna persona ni a los roles propios. Sube la versión de caché de permisos para que las sesiones
// vigentes lo vean. Idempotente. Requiere V213.
type V214RestaurantCashBalancesPerm struct{}

func (V214RestaurantCashBalancesPerm) Version() int { return 214 }
func (V214RestaurantCashBalancesPerm) Name() string { return "restaurant_cash_balances_perm" }

func (V214RestaurantCashBalancesPerm) Up(db *gorm.DB) error {
	mig := db.Migrator()
	if !mig.HasTable("tenant_roles") || !mig.HasTable("tenant_permissions") || !mig.HasTable("tenant_role_permissions") {
		return nil
	}
	// Crea el permiso en el catálogo (y los roles de sistema si faltaran: nacen ya con c.b).
	if err := staff.SeedRestaurantRoles(db); err != nil {
		return err
	}
	var perm database.TenantPermission
	if err := db.Where("module = ? AND action = ? AND product = ?", "rest_cash", "balances", database.ProductTukichef).First(&perm).Error; err != nil {
		return err
	}
	var role database.TenantRole
	err := db.Where("name = ? AND product = ? AND is_system = ?", "Admin restaurante", database.ProductTukichef, true).First(&role).Error
	if err == nil {
		var link database.TenantRolePermission
		if err := db.Where(database.TenantRolePermission{RoleID: role.ID, PermissionID: perm.ID}).FirstOrCreate(&link).Error; err != nil {
			return err
		}
	} else if err != gorm.ErrRecordNotFound {
		return err
	}
	return staff.New(db).BumpPermCacheVersion()
}
