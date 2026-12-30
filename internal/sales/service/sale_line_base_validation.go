package service

import (
	"fmt"
	"strings"

	"tukifac/pkg/database"
	"tukifac/pkg/money"
)

// ValidateElectronicLineBases rechaza, en factura y boleta, las líneas cuya base sin IGV queda en 0.00 al
// redondear a los 2 decimales del XML: SUNAT no cuenta su tributo y rechaza el comprobante completo (3105).
// Se mira el resultado y no el porcentaje: un 99.99% sobre S/ 57 muestra un total de 0.01 (con IGV) pero
// declara base 0.00. Con descuento global la línea declara la base previa a ese descuento.
func ValidateElectronicLineBases(sunatCode string, items []database.TenantSaleItem) error {
	if code := strings.TrimSpace(sunatCode); code != "01" && code != "03" {
		return nil
	}
	var names []string
	for _, it := range items {
		if money.RoundDisplay(it.Subtotal+it.GlobalDiscountSubtotal) > 0 {
			continue
		}
		name := strings.TrimSpace(it.Description)
		if name == "" {
			name = strings.TrimSpace(it.Code)
		}
		names = append(names, fmt.Sprintf("«%s» (cant. %g)", name, it.Quantity))
	}
	if len(names) == 0 {
		return nil
	}
	return fmt.Errorf("estas líneas quedan en S/ 0.00 sin IGV y SUNAT rechazaría el comprobante: %s. "+
		"Baje el descuento; si es un regalo, regístrelo como bonificación (afectación IGV 15)", strings.Join(names, ", "))
}
