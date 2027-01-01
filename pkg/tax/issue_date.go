package tax

import (
	"time"

	"tukifac/pkg/datespe"
)

// Tasa especial de restaurantes y hoteles (Ley 32219, IGV + IPM): 10.5 % hasta el 31/12/2026 y 15 % en 2027.
const (
	specialRateUntil2026 = 10.5
	specialRate2027      = 15.0
	specialRate2027Start = "2027-01-01"
)

// ForIssueDate ajusta la tasa de la empresa a la fecha de emisión del documento. La configuración guarda
// solo la tasa vigente, así que una empresa que ya está en 15 % registra con 10.5 % lo que fecha en 2026.
// El día se mira en hora de Perú. Sin fecha (cero) se asume hoy y no se toca nada.
func (c Config) ForIssueDate(issueDate time.Time) Config {
	if c.TaxRate == specialRate2027 && !issueDate.IsZero() &&
		issueDate.In(datespe.Location()).Format("2006-01-02") < specialRate2027Start {
		c.TaxRate = specialRateUntil2026
	}
	return c
}
