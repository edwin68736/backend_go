package tenantmigrations

import (
	"tukifac/internal/restaurant/staff"
	"tukifac/pkg/database"

	"gorm.io/gorm"
)

// V216RestaurantOrdersPricePerm agrega el permiso fino o.pr («Modificar el precio de venta de los
// productos al vender») de Tukichef. Hasta ahora cualquiera con acceso al POS o a la mesa podía cambiar el
// precio; para no quitárselo de golpe a quien ya lo hacía, lo recibe:
//   - los roles de sistema «Admin restaurante», «Supervisor de sala» y «Cajero de restaurante», y
//   - todo rol (propio o de sistema) de Tukichef que pueda usar el POS (p.u) o cobrar (o.ch).
//
// Los roles sin esas capacidades (mozo, cocina, reparto) no lo reciben: es justo el candado que se quería.
// No toca a ninguna persona. Sube la versión de caché de permisos para que las sesiones vigentes lo vean.
// Idempotente. Requiere V213.
type V216RestaurantOrdersPricePerm struct{}

func (V216RestaurantOrdersPricePerm) Version() int { return 216 }
func (V216RestaurantOrdersPricePerm) Name() string { return "restaurant_orders_price_perm" }

func (V216RestaurantOrdersPricePerm) Up(db *gorm.DB) error {
	mig := db.Migrator()
	if !mig.HasTable("tenant_roles") || !mig.HasTable("tenant_permissions") || !mig.HasTable("tenant_role_permissions") {
		return nil
	}
	// Crea el permiso en el catálogo (y los roles de sistema si faltaran: nacen ya con o.pr).
	if err := staff.SeedRestaurantRoles(db); err != nil {
		return err
	}
	var price database.TenantPermission
	if err := db.Where("module = ? AND action = ? AND product = ?", "rest_orders", "price", database.ProductTukichef).First(&price).Error; err != nil {
		return err
	}

	roleIDs := map[uint]struct{}{}
	var sys []database.TenantRole
	if err := db.Where("product = ? AND is_system = ? AND name IN ?", database.ProductTukichef, true,
		[]string{"Admin restaurante", "Supervisor de sala", "Cajero de restaurante"}).Find(&sys).Error; err != nil {
		return err
	}
	for _, r := range sys {
		roleIDs[r.ID] = struct{}{}
	}
	// Roles que ya podían usar el POS o cobrar.
	var capable []uint
	if err := db.Table("tenant_role_permissions").
		Select("DISTINCT tenant_role_permissions.role_id").
		Joins("JOIN tenant_permissions ON tenant_permissions.id = tenant_role_permissions.permission_id").
		Joins("JOIN tenant_roles ON tenant_roles.id = tenant_role_permissions.role_id").
		Where("tenant_roles.product = ? AND tenant_permissions.product = ? AND ((tenant_permissions.module = ? AND tenant_permissions.action = ?) OR (tenant_permissions.module = ? AND tenant_permissions.action = ?))",
			database.ProductTukichef, database.ProductTukichef, "rest_pos", "use", "rest_orders", "charge").
		Scan(&capable).Error; err != nil {
		return err
	}
	for _, id := range capable {
		roleIDs[id] = struct{}{}
	}

	for id := range roleIDs {
		var link database.TenantRolePermission
		if err := db.Where(database.TenantRolePermission{RoleID: id, PermissionID: price.ID}).FirstOrCreate(&link).Error; err != nil {
			return err
		}
	}
	return staff.New(db).BumpPermCacheVersion()
}
