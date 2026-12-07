package handler

import (
	"strconv"
	"time"

	"tukifac/internal/fiscal/summary"
	"tukifac/pkg/branchscope"
	"tukifac/pkg/middleware"
	"tukifac/pkg/saas"

	"github.com/gofiber/fiber/v3"
)

var weeklyStatusNow = time.Now

const weeklyDocsPerPage = 8

// canSeeWeeklyNotice: puede ver o enviar comprobantes y no es una sesión con PIN.
func canSeeWeeklyNotice(c fiber.Ctx) bool {
	claims, ok := c.Locals("tenant_claims").(*middleware.TenantClaims)
	return ok && claims != nil && claims.AuthMethod != "pin" &&
		(middleware.TenantHasPermission(claims.Permissions, "billing.view") ||
			middleware.TenantHasPermission(claims.Permissions, "billing.send"))
}

// WeeklySunatStatusAPI GET /billing/weekly-sunat-status — {show, week, total} para la felicitación semanal.
//
// Responde show=false (nunca 403) a quien no debe verla, para no ensuciar la consola de cajeros y mozos: solo la ve
// quien puede ver o enviar comprobantes, y no las sesiones con PIN.
func (h *BillingHandler) WeeklySunatStatusAPI(c fiber.Ctx) error {
	open, monday, week := summary.WeekWindow(weeklyStatusNow().In(saas.LimaLocation()))
	res := fiber.Map{"show": false, "week": week, "total": 0}

	if !open || !canSeeWeeklyNotice(c) {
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

// WeeklySunatDocumentsAPI GET /billing/weekly-sunat-status/documents?page=N — resumen por tipo y comprobantes de la
// semana, paginados. A diferencia del veredicto, la lista respeta las sucursales que el usuario puede ver.
func (h *BillingHandler) WeeklySunatDocumentsAPI(c fiber.Ctx) error {
	open, monday, _ := summary.WeekWindow(weeklyStatusNow().In(saas.LimaLocation()))
	if !open || !canSeeWeeklyNotice(c) {
		return c.JSON(summary.WeekDocs{Items: []summary.WeekDoc{}, ByType: map[string]int{}, Page: 1, PerPage: weeklyDocsPerPage})
	}
	page, _ := strconv.Atoi(c.Query("page"))
	res, err := summary.DocumentsSince(db(c), monday, page, weeklyDocsPerPage)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(res)
}
