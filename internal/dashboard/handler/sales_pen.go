package handler

import (
	"log/slog"
	"sort"
	"time"

	"gorm.io/gorm"

	"tukifac/pkg/logger"
	"tukifac/pkg/salecurrency"
	"tukifac/pkg/salestotals"
)

// Los totales de ventas del dashboard se suman en SOLES: una venta en USD aporta total × TC de la venta (las ventas en soles,
// igual que siempre). Antes se sumaban los dólares como si fueran soles.
//
//   - salesTotalPEN: sobre la tabla `tenant_sales` (cabecera de venta).
//
// El recargo al consumo (cargo 46) se RESTA: está dentro de `total` porque el cliente lo paga, pero no es ingreso del negocio sino de los
// trabajadores, así que no debe inflar ventas, ticket promedio ni utilidad. Las líneas (`si.total`) nunca lo incluyen.
//   - saleLineTotalPEN: sobre una línea `si` de `tenant_sale_items` unida a su venta con alias `s`.
var (
	salesTotalPEN    = salecurrency.TotalPENSQL("tenant_sales", "(tenant_sales.total - COALESCE(tenant_sales.service_charge_amount, 0))")
	saleLineTotalPEN = salecurrency.TotalPENSQL("s", "si.total")
)

// sumSalesPENSelect devuelve la expresión Select de una suma de ventas en soles.
func sumSalesPENSelect() string { return "COALESCE(SUM(" + salesTotalPEN + "), 0)" }

// subtractCreditNotes resta de `total` las notas de crédito aceptadas que reducen un comprobante vigente (descuentos, devoluciones y
// disminuciones de valor: motivos 04-10). Las notas por anulación no se restan: su original ya está fuera de la suma (status
// cancelled). La definición vive en pkg/salestotals, la misma que usan los reportes, para que dashboard y reporte coincidan.
// userID 0 = sin filtro de usuario. Un error se registra y deja el total sin ajuste (nunca rompe el dashboard).
func subtractCreditNotes(tdb *gorm.DB, total *float64, from, toExclusive time.Time, branchID, userID uint) {
	v, err := salestotals.CreditNotesPEN(tdb, salestotals.Filter{From: from, To: toExclusive, BranchID: branchID, UserID: userID, ExcludeServiceCharge: true})
	if err != nil {
		logger.L.Warn("dashboard_credit_notes_failed", slog.Any("error", err))
		return
	}
	*total -= v
}

// subtractCreditNotesDaily aplica las notas de crédito a la serie diaria, en el día de emisión de la NOTA (como el SIRE). Un día con
// notas y sin ventas se agrega con importe negativo.
func subtractCreditNotesDaily(tdb *gorm.DB, daily []dailyRow, from, toExclusive time.Time, branchID, userID uint) []dailyRow {
	byDay, err := salestotals.CreditNotesByDay(tdb, salestotals.Filter{From: from, To: toExclusive, BranchID: branchID, UserID: userID, ExcludeServiceCharge: true})
	if err != nil {
		logger.L.Warn("dashboard_credit_notes_daily_failed", slog.Any("error", err))
		return daily
	}
	for i := range daily {
		key := daily[i].Day
		if len(key) > 10 {
			key = key[:10]
		}
		if v, ok := byDay[key]; ok {
			daily[i].Sales -= v
			delete(byDay, key)
		}
	}
	for day, v := range byDay {
		daily = append(daily, dailyRow{Day: day, Sales: -v})
	}
	sort.Slice(daily, func(i, j int) bool { return daily[i].Day < daily[j].Day })
	return daily
}
