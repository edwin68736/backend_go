package branch

import (
	"strings"

	"github.com/gofiber/fiber/v3"
)

// HeaderClientApp lo envía Tukichef (el POS de restaurante) en cada petición. Tukifac (ERP) no lo envía.
const HeaderClientApp = "X-Client-App"

// ClientAppTukichef valor de HeaderClientApp para el POS de restaurante.
const ClientAppTukichef = "tukichef"

// IsRestaurantClient: la petición viene de Tukichef. Solo ahí rige la sucursal «dueña» de un plato
// (tenant_products.branch_id, la carta del restaurante). En el ERP la disponibilidad de un producto por sucursal la
// define únicamente la asignación (tenant_product_branches, pkg/productbranch) y su stock.
func IsRestaurantClient(c fiber.Ctx) bool {
	return strings.EqualFold(strings.TrimSpace(c.Get(HeaderClientApp)), ClientAppTukichef)
}
