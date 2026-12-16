package detraccion

import (
	"math"

	"tukifac/pkg/money"
)

// RoundDetractionAmount redondea el monto de la detracción al entero más próximo: una fracción de
// 0.50 o más sube al entero siguiente, menor a 0.50 baja. Se limpia primero el ruido de coma flotante
// (20.4999999 vs 20.50) con RoundSunat para no depender de la representación binaria.
func RoundDetractionAmount(v float64) float64 {
	return math.Floor(money.RoundSunat(v) + 0.5)
}
