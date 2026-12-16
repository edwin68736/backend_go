package service

import "strings"

// MaxConsumptionLabelLen es el largo de tenant_sales.print_consumption_label (V211).
const MaxConsumptionLabelLen = 60

// NormalizeConsumptionLabel limpia el texto de una venta «por consumo»: sin espacios sobrantes y recortado al largo de la columna.
// Vacío = comprobante detallado (lo normal).
func NormalizeConsumptionLabel(raw string) string {
	label := strings.Join(strings.Fields(raw), " ")
	if r := []rune(label); len(r) > MaxConsumptionLabelLen {
		label = strings.TrimSpace(string(r[:MaxConsumptionLabelLen]))
	}
	return label
}
