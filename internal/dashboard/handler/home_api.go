package handler

import (
	"math"
	"time"

	"github.com/gofiber/fiber/v3"
	"gorm.io/gorm"

	"tukifac/pkg/branch"
	"tukifac/pkg/database"
	"tukifac/pkg/middleware"
	"tukifac/pkg/salecurrency"
	"tukifac/pkg/salescope"
)

// Resumen de la página de Inicio (GET /api/home/summary).
//
// Inicio NO es el Dashboard: el Dashboard (analítica, utilidades) exige dashboard.view; Inicio lo ve
// cualquier usuario autenticado, así que sus cifras salen de este endpoint propio, sin ese permiso.
// A cambio, nunca devuelve más de lo que le corresponde al usuario de la sesión:
//
//   - Datos: quien no ve todas las sucursales/usuarios (no Administrador) recibe SOLO sus propias ventas y
//     compras. El `?user_id=` NO se acepta aquí (el selector de usuario es del Dashboard).
//   - Bloques: las ventas solo se calculan si el rol puede ver/crear ventas, y las compras solo si puede ver
//     compras. Lo que no le corresponde no se calcula ni se envía (`visible.*` = false).

// homeUserScope devuelve el usuario al que se acotan las cifras de Inicio (0 = toda la empresa).
func homeUserScope(c fiber.Ctx) uint {
	if branch.IsBranchAdmin(c) {
		return 0
	}
	if self, _ := c.Locals("user_id").(uint); self != 0 {
		return self
	}
	// Sin identidad no se puede acotar: el valor imposible no devuelve filas en vez de mostrar la empresa entera.
	return math.MaxUint32
}

type homeVisibility struct {
	Sales     bool `json:"sales"`
	Purchases bool `json:"purchases"`
}

// homeVisibilityFor decide qué bloques de Inicio le corresponden al rol de la sesión.
func homeVisibilityFor(claims *middleware.TenantClaims) homeVisibility {
	return homeVisibility{
		Sales: middleware.HasPermission(claims, "sales.view") ||
			middleware.HasPermission(claims, "sales.pos") ||
			middleware.HasPermission(claims, "sales.create"),
		Purchases: middleware.HasPermission(claims, "purchases.view"),
	}
}

// homeSalesTotal: ventas emitidas (sin notas) del período en soles, menos notas de crédito. userID 0 = todos.
func homeSalesTotal(tdb *gorm.DB, from, to time.Time, branchID, userID uint) float64 {
	q := salescope.EmittedSalesNoNotes(tdb.Model(&database.TenantSale{})).
		Scopes(branchScope(branchID)).
		Where("tenant_sales.status != ?", "cancelled").
		Where("tenant_sales.issue_date >= ? AND tenant_sales.issue_date < ?", from, to)
	if userID != 0 {
		q = q.Where("tenant_sales.user_id = ?", userID)
	}
	var total float64
	q.Select(sumSalesPENSelect()).Scan(&total)
	subtractCreditNotes(tdb, &total, from, to, branchID, userID)
	return total
}

// homePurchasesTotal: compras no anuladas del período en soles. userID 0 = todas.
func homePurchasesTotal(tdb *gorm.DB, from, to time.Time, branchID, userID uint) float64 {
	q := tdb.Model(&database.TenantPurchase{}).
		Scopes(purchaseBranchScope(branchID)).
		Where("status != ?", "cancelled").
		Where("issue_date >= ? AND issue_date < ?", from, to)
	if userID != 0 {
		q = q.Where("user_id = ?", userID)
	}
	var total float64
	q.Select("COALESCE(SUM(" + salecurrency.TotalPENSQL("", "total") + "), 0)").Scan(&total)
	return total
}

type homeMonthAmount struct {
	Month  int     `json:"month"`
	Year   int     `json:"year"`
	Amount float64 `json:"amount"`
}

// GET /api/home/summary
func (h *DashboardHandler) HomeSummaryAPI(c fiber.Ctx) error {
	tdb := db(c)
	if tdb == nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "sin contexto de empresa"})
	}
	claims, _ := c.Locals("tenant_claims").(*middleware.TenantClaims)
	vis := homeVisibilityFor(claims)
	userID := homeUserScope(c)
	// Sucursal: quien ve todas ve la empresa entera; el resto, solo la suya (mismo criterio que el Dashboard).
	branchID := branch.ResolveReportBranchFilter(c, 0, true)

	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	todayEnd := todayStart.AddDate(0, 0, 1)
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local)
	monthEnd := monthStart.AddDate(0, 1, 0)

	out := fiber.Map{
		"visible": vis,
		"scope":   fiber.Map{"only_mine": userID != 0},
	}

	if vis.Sales {
		cmp := comparisonWindow(monthStart, monthEnd, now)
		// Tendencia: los últimos 6 meses terminando en el actual (cruza de año si hace falta).
		series := make([]homeMonthAmount, 0, 6)
		for i := 5; i >= 0; i-- {
			s := monthStart.AddDate(0, -i, 0)
			series = append(series, homeMonthAmount{
				Month:  int(s.Month()),
				Year:   s.Year(),
				Amount: homeSalesTotal(tdb, s, s.AddDate(0, 1, 0), branchID, userID),
			})
		}
		out["sales_today"] = homeSalesTotal(tdb, todayStart, todayEnd, branchID, userID)
		out["sales_month"] = series[len(series)-1].Amount
		out["sales_prev_month_same_days"] = homeSalesTotal(tdb, cmp.From, cmp.ToExclusive, branchID, userID)
		out["month_compare_label"] = cmp.Label
		out["sales_series"] = series
	}
	if vis.Purchases {
		out["purchases_today"] = homePurchasesTotal(tdb, todayStart, todayEnd, branchID, userID)
		out["purchases_month"] = homePurchasesTotal(tdb, monthStart, monthEnd, branchID, userID)
	}
	return c.JSON(out)
}
