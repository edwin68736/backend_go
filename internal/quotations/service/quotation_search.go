package service

import (
	"regexp"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// quotationSerieNumero reconoce "COT-46", "COT 46" o "cot-00000046": serie + correlativo sin ceros a la izquierda.
var quotationSerieNumero = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9]{0,9})[\s-]+0*(\d+)$`)

// applyQuotationSearch aplica la búsqueda libre del listado de cotizaciones. Encuentra por:
//   - serie y número del documento (COT-00000046, también "COT-46");
//   - RUC / DNI / otro documento del cliente;
//   - razón social o nombre comercial del cliente;
//   - observaciones de la cotización.
//
// Todo va dentro de un único paréntesis OR: el resto de filtros (sucursal, estado, fechas) se siguen
// combinando con AND y no se rompen por el OR.
func applyQuotationSearch(q *gorm.DB, raw string) *gorm.DB {
	term := strings.TrimSpace(raw)
	if term == "" {
		return q
	}
	like := "%" + term + "%"
	cond := "number LIKE ? OR series LIKE ? OR notes LIKE ? OR contact_id IN (" +
		"SELECT id FROM tenant_contacts WHERE doc_number LIKE ? OR business_name LIKE ? OR trade_name LIKE ?)"
	args := []interface{}{like, like, like, like, like, like}

	if m := quotationSerieNumero.FindStringSubmatch(term); m != nil {
		if n, err := strconv.ParseUint(m[2], 10, 32); err == nil {
			cond += " OR (series = ? AND correlative = ?)"
			args = append(args, strings.ToUpper(m[1]), uint(n))
		}
	}
	return q.Where("("+cond+")", args...)
}
