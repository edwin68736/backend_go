package handler

import (
	"strconv"
	"time"

	"tukifac/internal/fiscal/summary"
	"tukifac/pkg/branchscope"
	"tukifac/pkg/database"
	"tukifac/pkg/middleware"
	"tukifac/pkg/saas"

	"github.com/gofiber/fiber/v3"
)

var weeklyStatusNow = time.Now

const weeklyDocsPerPage = 8

// weeklyPreviewUntil devuelve hasta cuándo el superadmin dejó activada la vista previa del aviso para el tenant de la
// petición (nil si no hay). Es una variable para poder sustituirla en los tests.
var weeklyPreviewUntil = func(c fiber.Ctx) *time.Time {
	claims, ok := c.Locals("tenant_claims").(*middleware.TenantClaims)
	if !ok || claims == nil || claims.TenantID == 0 || database.CentralDB == nil {
		return nil
	}
	var t database.Tenant
	if err := database.CentralDB.Select("id", "weekly_notice_preview_until").First(&t, claims.TenantID).Error; err != nil {
		return nil
	}
	return t.WeeklyNoticePreviewUntil
}

// weeklyPreviewWeek: identificador de la vista previa (distinto del de la semana real, así no consume ni se confunde
// con el «ya lo vio» del aviso automático). Cada vez que se activa cambia, y el aviso vuelve a mostrarse una vez.
func weeklyPreviewWeek(until time.Time) string {
	return "preview-" + strconv.FormatInt(until.Unix(), 10)
}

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
	now := weeklyStatusNow().In(saas.LimaLocation())
	open, monday, week := summary.WeekWindow(now)
	res := fiber.Map{"show": false, "week": week, "total": 0}

	if !canSeeWeeklyNotice(c) {
		return c.JSON(res)
	}

	// Vista previa activada por el superadmin para este tenant: se muestra ya, con la semana en curso.
	if until := weeklyPreviewUntil(c); until != nil && until.After(now) {
		all := branchscope.System(db(c), "billing: vista previa de la felicitación semanal")
		total, _, err := summary.CountSince(all, monday)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		res["show"], res["week"], res["total"], res["preview"] = true, weeklyPreviewWeek(*until), total, true
		return c.JSON(res)
	}

	if !open {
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
	now := weeklyStatusNow().In(saas.LimaLocation())
	open, monday, _ := summary.WeekWindow(now)
	if until := weeklyPreviewUntil(c); until != nil && until.After(now) {
		open = true // vista previa activa: la lista también debe poder consultarse fuera de viernes
	}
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
