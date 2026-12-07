package handler

import (
	"time"

	"tukifac/internal/fiscal/summary"
	"tukifac/pkg/branchscope"
	"tukifac/pkg/middleware"
	"tukifac/pkg/saas"

	"github.com/gofiber/fiber/v3"
)

var weeklyStatusNow = time.Now

// WeeklySunatStatusAPI GET /billing/weekly-sunat-status — {show, week, total} para la felicitación semanal.
//
// Responde show=false (nunca 403) a quien no debe verla, para no ensuciar la consola de cajeros y mozos: solo la ve
// quien puede ver o enviar comprobantes, y no las sesiones con PIN.
func (h *BillingHandler) WeeklySunatStatusAPI(c fiber.Ctx) error {
	open, monday, week := summary.WeekWindow(weeklyStatusNow().In(saas.LimaLocation()))
	res := fiber.Map{"show": false, "week": week, "total": 0}

	claims, ok := c.Locals("tenant_claims").(*middleware.TenantClaims)
	if !open || !ok || claims == nil || claims.AuthMethod == "pin" ||
		!(middleware.TenantHasPermission(claims.Permissions, "billing.view") ||
			middleware.TenantHasPermission(claims.Permissions, "billing.send")) {
		return c.JSON(res)
	}

	// El veredicto es del tenant completo (todas las sucursales), aunque el usuario esté en una: solo sale un conteo.
	all := branchscope.System(db(c), "billing: felicitación semanal (conteo de todo el tenant)")
	total, notAccepted, err := summary.CountSince(all, monday)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	res["total"] = total
	res["show"] = total > 0 && notAccepted == 0
	return c.JSON(res)
}
