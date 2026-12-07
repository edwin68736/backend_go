package summary

import (
	"fmt"
	"time"

	"gorm.io/gorm"
)

// Felicitación semanal: si todos los comprobantes emitidos en la semana fueron aceptados por SUNAT, el tenant ve un
// aviso desde el viernes a las 18:00 hasta el domingo (hora de Lima). Usa las mismas consultas que la lista
// «Comprobantes por tenant» del panel central, pero en vivo sobre la BD del tenant: el resumen central se refresca cada
// 6 horas y podría felicitar con datos atrasados.

// weeklyNoticeHour: hora del viernes desde la que se muestra.
const weeklyNoticeHour = 18

// WeekWindow indica si en `now` (ya en hora de Lima) toca mostrar el aviso, el lunes de esa semana (YYYY-MM-DD) y su
// identificador ISO (p. ej. 2026-W50), que el cliente usa para mostrarlo una sola vez.
func WeekWindow(now time.Time) (open bool, monday, week string) {
	offset := (int(now.Weekday()) + 6) % 7 // lunes = 0 … domingo = 6
	monday = now.AddDate(0, 0, -offset).Format(dateLayout)
	y, w := now.ISOWeek()
	week = fmt.Sprintf("%d-W%02d", y, w)
	open = offset > 4 || (offset == 4 && now.Hour() >= weeklyNoticeHour)
	return open, monday, week
}

// CountSince cuenta los comprobantes electrónicos (ventas, notas y guías) emitidos desde `from` y cuántos de ellos NO
// están aceptados (pendientes, en envío, con error o rechazados).
func CountSince(db *gorm.DB, from string) (total, notAccepted int, err error) {
	rows, err := scanSales(db, from)
	if err != nil {
		return 0, 0, fmt.Errorf("ventas: %w", err)
	}
	if db.Migrator().HasTable("tenant_despatches") {
		g, err := scanDespatches(db, from)
		if err != nil {
			return 0, 0, fmt.Errorf("guías: %w", err)
		}
		for k, v := range g {
			rows[k] = v
		}
	}
	for k, v := range rows {
		total += v.Cnt
		if k.Status != "accepted" {
			notAccepted += v.Cnt
		}
	}
	return total, notAccepted, nil
}
