package service

import (
	"strings"

	"tukifac/pkg/database"
	"tukifac/pkg/money"
	"tukifac/pkg/salestotals"
)

// applyCreditNotesToSummary resta del bloque SUNAT del resumen las notas de crédito que reducen venta vigente.
//
// Las notas no aparecen entre las filas cuando el filtro es «Facturas + boletas» (su serie es 07), por eso no se pueden sacar de los
// ids del listado: se consultan aparte con los filtros que tienen sentido para una nota (fechas, sucursal, usuario, cliente). Si el
// usuario filtró por algo que una nota no puede cumplir (método de pago, solo anuladas, estado de cobro, solo notas de venta) no se
// resta nada: el resumen describe exactamente las filas que se ven.
func (s *SaleService) applyCreditNotesToSummary(summary *SaleListSummary, p SaleListParams) error {
	if !creditNotesApplyTo(p) {
		return nil
	}
	q := salestotals.CreditNotesScope(s.db.Model(&database.TenantSale{}))
	if p.BranchID > 0 {
		q = q.Where("tenant_sales.branch_id = ?", p.BranchID)
	}
	if p.ContactID > 0 {
		q = q.Where("tenant_sales.contact_id = ?", p.ContactID)
	}
	if p.UserID > 0 {
		q = q.Where("tenant_sales.user_id = ?", p.UserID)
	}
	if p.SellerUserID > 0 {
		q = q.Where("COALESCE((SELECT tsfp.seller_user_id FROM tenant_sale_fiscal_profiles tsfp WHERE tsfp.sale_id = tenant_sales.id), tenant_sales.user_id) = ?", p.SellerUserID)
	}
	if p.DateFrom != nil {
		q = q.Where("tenant_sales.issue_date >= ?", p.DateFrom)
	}
	if p.DateTo != nil {
		q = q.Where("tenant_sales.issue_date <= ?", p.DateTo)
	}
	if types := affectedDocTypes(p); types != nil {
		q = q.Where("tenant_sales.original_sale_id IN (SELECT o2.id FROM tenant_sales o2 WHERE o2.doc_type IN ?)", types)
	}
	if t := strings.TrimSpace(p.Query); t != "" {
		like := "%" + t + "%"
		q = q.Joins("LEFT JOIN tenant_contacts tc_nc ON tc_nc.id = tenant_sales.contact_id").
			Where("tc_nc.business_name LIKE ? OR tc_nc.doc_number LIKE ?", like, like)
	}
	v, err := salestotals.SumPEN(q)
	if err != nil {
		return err
	}
	summary.SumCreditNotes = money.RoundDisplay(v)
	summary.SumSunat = summary.SumSunatGross - summary.SumCreditNotes
	summary.SumBusiness = summary.SumSunat + summary.SumNotaVenta
	return nil
}

// creditNotesApplyTo: el filtro del listado admite notas de crédito.
func creditNotesApplyTo(p SaleListParams) bool {
	if p.PaymentMethod != "" || p.PaymentMode != "" || p.Status != "" || p.BillingStatus != "" || p.CancelledFilter == "only" {
		return false
	}
	if p.DocType != "" {
		switch strings.ToUpper(strings.TrimSpace(p.DocType)) {
		case "FACTURA", "BOLETA", "NOTA_CREDITO":
		default:
			return false
		}
	}
	if len(p.SunatCodes) == 0 {
		return true
	}
	for _, c := range p.SunatCodes {
		switch strings.TrimSpace(c) {
		case "01", "03", "07":
			return true
		}
	}
	return false
}

// affectedDocTypes tipos de comprobante cuyo total entra en el bloque SUNAT según el filtro: solo facturas, solo boletas, o ambos (nil).
// Una nota de crédito pertenece al reporte del documento que corrige, no al suyo: con «Solo facturas» no deben restar las notas de boletas.
func affectedDocTypes(p SaleListParams) []string {
	has := map[string]bool{}
	for _, c := range p.SunatCodes {
		switch strings.TrimSpace(c) {
		case "01":
			has["FACTURA"] = true
		case "03":
			has["BOLETA"] = true
		}
	}
	switch strings.ToUpper(strings.TrimSpace(p.DocType)) {
	case "FACTURA":
		has = map[string]bool{"FACTURA": true}
	case "BOLETA":
		has = map[string]bool{"BOLETA": true}
	}
	if len(has) != 1 {
		return nil
	}
	for t := range has {
		return []string{t}
	}
	return nil
}
