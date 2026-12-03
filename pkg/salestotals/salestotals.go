// Package salestotals es la ÚNICA definición de "cuánto se vendió" para el dashboard, los reportes de ventas y el
// módulo contable. Antes cada pantalla armaba su propio SQL y diferían en tres puntos:
//
//   - Notas de crédito parciales (motivos 04-10: descuento, disminución de valor, devolución): dejan la venta original vigente,
//     pero ningún total las restaba. La venta quedaba sobrestimada por el monto de la nota.
//   - Notas de venta (serie SUNAT «00»): son ventas válidas del negocio pero no son documentos SUNAT. No tenían separación, así que
//     no había forma de comparar el total contra el SIRE.
//   - Moneda: el SIRE está en soles; todo se lleva a PEN con el tipo de cambio de cada venta.
//
// Resultado (Totals), siempre en SOLES:
//
//	Sunat       facturas y boletas vigentes (01/03) menos las notas de crédito que las reducen. Es lo que debe cuadrar con el SIRE.
//	NotaVenta   notas de venta vigentes (no SUNAT). Una NV que ya tiene un comprobante hijo vigente cuenta como ese comprobante.
//	Business    Sunat + NotaVenta: el total de ventas del negocio (lo que muestra el dashboard).
package salestotals

import (
	"time"

	"gorm.io/gorm"

	"tukifac/pkg/database"
	"tukifac/pkg/salecurrency"
	"tukifac/pkg/salescope"
)

const (
	table = "tenant_sales"
	// kindSeries alias del JOIN a la serie que dice qué tipo de documento es (sunat_code).
	kindSeries = "st_kind_ds"
	// notaVentaSunatCode código de serie de una nota de venta (no se envía a SUNAT).
	notaVentaSunatCode = "00"
)

// notaVentaExpr: la venta es una nota de venta. La serie manda (sunat_code '00'); doc_type NOTA_VENTA cubre datos antiguos sin serie.
const notaVentaExpr = "(COALESCE(" + kindSeries + ".sunat_code, '') = '" + notaVentaSunatCode + "' OR " + table + ".doc_type = 'NOTA_VENTA')"

// totalPEN importe de la venta en soles (USD × TC de la venta; PEN o USD sin TC quedan igual).
var totalPEN = salecurrency.TotalPENSQL(table, table+".total")

// totalPENNoCharge igual que totalPEN pero sin el recargo al consumo (cargo 46): está dentro de total porque el cliente lo paga, pero no es
// ingreso del negocio. El dashboard lo excluye; el SIRE/registro de ventas lo incluye en el total del comprobante.
var totalPENNoCharge = salecurrency.TotalPENSQL(table, "("+table+".total - COALESCE("+table+".service_charge_amount, 0))")

// Totals resultado en soles. Todos los campos son importes con IGV (total del documento).
type Totals struct {
	Sunat       float64 `json:"sunat"`
	NotaVenta   float64 `json:"nota_venta"`
	Business    float64 `json:"business"`
	CreditNotes float64 `json:"credit_notes"` // ya descontado dentro de Sunat; informativo
	GrossSunat  float64 `json:"gross_sunat"`  // Sunat antes de restar notas de crédito
}

// Filter acota el cálculo. From/To definen [From, To) sobre issue_date; el resto filtra solo si es > 0.
type Filter struct {
	From, To time.Time
	BranchID uint
	UserID   uint
	// ExcludeServiceCharge resta el recargo al consumo del importe (criterio del dashboard).
	ExcludeServiceCharge bool
}

func (f Filter) apply(db *gorm.DB) *gorm.DB {
	if !f.From.IsZero() {
		db = db.Where(table+".issue_date >= ?", f.From)
	}
	if !f.To.IsZero() {
		db = db.Where(table+".issue_date < ?", f.To)
	}
	if f.BranchID > 0 {
		db = db.Where(table+".branch_id = ?", f.BranchID)
	}
	if f.UserID > 0 {
		db = db.Where(table+".user_id = ?", f.UserID)
	}
	return db
}

func joinKind(db *gorm.DB) *gorm.DB {
	return db.Joins("LEFT JOIN tenant_document_series " + kindSeries + " ON " + kindSeries + ".id = " + table + ".series_id")
}

// LiveSales: ventas que cuentan (regla de fecha de emisión, sin notas, sin anuladas).
func LiveSales(db *gorm.DB) *gorm.DB {
	return salescope.EmittedSalesNoNotes(db).Where(table + ".status <> 'cancelled'")
}

// reducingCreditNotes: notas de crédito que restan venta. Aceptadas (o con observaciones) y cuyo comprobante original SIGUE
// vigente: si el original quedó anulado (nota por anulación, motivo 01) ya está fuera de LiveSales y restar la nota lo
// descontaría dos veces. Subconsulta NO correlacionada (incidente 2026-10-09: una correlacionada por fila agotó el pool).
//
// El estado propio de la nota no se mira: Tukifac puede marcarla «cancelled» al anular la venta de origen y sigue siendo un
// documento válido (misma regla que accounting.SalesDocs).
func reducingCreditNotes(db *gorm.DB) *gorm.DB {
	return db.
		Where(table+".doc_type = ?", salescope.DocTypeCreditNote).
		Where(table+".billing_status IN ?", []string{"accepted", "observed"}).
		Where(table + ".original_sale_id IN (SELECT o.id FROM tenant_sales o WHERE o.status <> 'cancelled' AND o.deleted_at IS NULL)")
}

func (f Filter) amount() string {
	if f.ExcludeServiceCharge {
		return totalPENNoCharge
	}
	return totalPEN
}

func sumPEN(db *gorm.DB, f Filter) (float64, error) {
	var v float64
	err := db.Select("COALESCE(SUM(" + f.amount() + "), 0)").Scan(&v).Error
	return v, err
}

// SunatSales / NotaVentaSales: LiveSales partido por tipo de documento. Requieren joinKind (lo aplica Compute).
func sunatSales(db *gorm.DB) *gorm.DB     { return LiveSales(joinKind(db)).Where("NOT " + notaVentaExpr) }
func notaVentaSales(db *gorm.DB) *gorm.DB { return LiveSales(joinKind(db)).Where(notaVentaExpr) }

// Compute calcula los totales del filtro. Cuatro consultas agregadas, sin cargar filas.
func Compute(db *gorm.DB, f Filter) (Totals, error) {
	var t Totals
	var err error
	if t.GrossSunat, err = sumPEN(f.apply(sunatSales(db.Model(&database.TenantSale{}))), f); err != nil {
		return Totals{}, err
	}
	if t.NotaVenta, err = sumPEN(f.apply(notaVentaSales(db.Model(&database.TenantSale{}))), f); err != nil {
		return Totals{}, err
	}
	if t.CreditNotes, err = sumPEN(f.apply(reducingCreditNotes(db.Model(&database.TenantSale{}))), f); err != nil {
		return Totals{}, err
	}
	t.Sunat = t.GrossSunat - t.CreditNotes
	t.Business = t.Sunat + t.NotaVenta
	return t, nil
}

// CreditNotesPEN suma en soles las notas de crédito que reducen venta vigente dentro del filtro (por la fecha de emisión de la NOTA,
// igual que el SIRE). El dashboard la resta de su suma de ventas.
func CreditNotesPEN(db *gorm.DB, f Filter) (float64, error) {
	return sumPEN(f.apply(reducingCreditNotes(db.Model(&database.TenantSale{}))), f)
}

// CreditNotesByDay igual que CreditNotesPEN pero agrupado por día (YYYY-MM-DD) para las series diarias.
func CreditNotesByDay(db *gorm.DB, f Filter) (map[string]float64, error) {
	var rows []struct {
		Day   string
		Total float64
	}
	err := f.apply(reducingCreditNotes(db.Model(&database.TenantSale{}))).
		Select("DATE(" + table + ".issue_date) AS day, COALESCE(SUM(" + f.amount() + "), 0) AS total").
		Group("DATE(" + table + ".issue_date)").Scan(&rows).Error
	out := make(map[string]float64, len(rows))
	for _, r := range rows {
		out[r.Day] = r.Total
	}
	return out, err
}

// SumByKind suma en soles, sobre `db` (consulta de tenant_sales YA filtrada por quien llama: ids del reporte, fechas, etc.), las ventas
// vigentes (no anuladas, no notas) partidas en documentos SUNAT y notas de venta. No aplica la regla de fecha de emisión: eso lo decide
// el que arma `db` (el reporte puede listar documentos crudos).
func SumByKind(db *gorm.DB) (sunat, notaVenta float64, err error) {
	var row struct{ Sunat, NotaVenta float64 }
	err = joinKind(db).
		Where(table+".status <> 'cancelled'").
		Where(table+".doc_type NOT IN ?", salescope.NoteDocTypes).
		Select("COALESCE(SUM(CASE WHEN " + notaVentaExpr + " THEN 0 ELSE " + totalPEN + " END), 0) AS sunat, " +
			"COALESCE(SUM(CASE WHEN " + notaVentaExpr + " THEN " + totalPEN + " ELSE 0 END), 0) AS nota_venta").
		Scan(&row).Error
	return row.Sunat, row.NotaVenta, err
}

// CreditNotesScope devuelve `db` restringido a las notas de crédito que reducen venta vigente. El llamador agrega sus filtros
// (fechas, sucursal, cliente…) y suma con SumPEN.
func CreditNotesScope(db *gorm.DB) *gorm.DB { return reducingCreditNotes(db) }

// SumPEN suma en soles el total de las filas de `db`.
func SumPEN(db *gorm.DB) (float64, error) { return sumPEN(db, Filter{}) }
