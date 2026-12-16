package service

import (
	"sort"
	"strings"
	"time"

	"tukifac/pkg/database"
	"tukifac/pkg/salescope"

	"gorm.io/gorm"
)

// CurrencyPurchases agrega las compras de un cliente en UNA moneda (PEN y USD nunca se suman entre sí).
type CurrencyPurchases struct {
	Currency    string  `json:"currency"`
	Count       int64   `json:"count"`
	Total       float64 `json:"total"`
	AvgTicket   float64 `json:"avg_ticket"`
	CreditNotes float64 `json:"credit_notes"`
	Net         float64 `json:"net"`
}

// PurchaseRef es la referencia mínima a una venta (primera/última compra).
type PurchaseRef struct {
	SaleID   uint      `json:"sale_id"`
	Number   string    `json:"number"`
	DocType  string    `json:"doc_type"`
	Date     time.Time `json:"date"`
	Total    float64   `json:"total"`
	Currency string    `json:"currency"`
}

// PurchasesSummary resume lo comprado por un cliente.
type PurchasesSummary struct {
	ByCurrency []CurrencyPurchases `json:"by_currency"`
	First      *PurchaseRef        `json:"first,omitempty"`
	Last       *PurchaseRef        `json:"last,omitempty"`
}

func normCurrency(c string) string {
	c = strings.ToUpper(strings.TrimSpace(c))
	if c == "" {
		return "PEN"
	}
	return c
}

// GetForProfile carga el contacto INCLUSO si fue eliminado (borrado lógico): un cliente con historial debe poder abrirse.
func (s *ContactService) GetForProfile(id uint) (*database.TenantContact, error) {
	var c database.TenantContact
	if err := s.db.Unscoped().First(&c, id).Error; err != nil {
		return nil, err
	}
	return &c, nil
}

// PurchasesFor calcula las compras del cliente. Reglas (las mismas de los reportes de ventas):
//   - no cuentan borradores ni anuladas;
//   - la nota de venta que ya tiene comprobante hijo vigente se omite (cuenta el comprobante: una sola compra, no dos);
//   - las notas de crédito/débito no son compras: las NC (no anuladas ni rechazadas por SUNAT) restan en "net";
//   - cada moneda por separado.
//
// branchID > 0 acota a una sucursal; 0 = todas.
func PurchasesFor(db *gorm.DB, contactID uint, branchID uint) (*PurchasesSummary, error) {
	base := func() *gorm.DB {
		q := salescope.EmittedSalesNoNotes(db.Model(&database.TenantSale{})).
			Where("tenant_sales.contact_id = ? AND tenant_sales.status NOT IN ?", contactID, []string{"cancelled", "draft"})
		if branchID > 0 {
			q = q.Where("tenant_sales.branch_id = ?", branchID)
		}
		return q
	}

	type agg struct {
		Currency string
		Cnt      int64
		Total    float64
	}
	var rows []agg
	if err := base().
		Select("COALESCE(NULLIF(TRIM(tenant_sales.currency), ''), 'PEN') AS currency, COUNT(*) AS cnt, COALESCE(SUM(tenant_sales.total), 0) AS total").
		Group("COALESCE(NULLIF(TRIM(tenant_sales.currency), ''), 'PEN')").
		Scan(&rows).Error; err != nil {
		return nil, err
	}

	byCur := map[string]*CurrencyPurchases{}
	for _, r := range rows {
		cur := normCurrency(r.Currency)
		cp := byCur[cur]
		if cp == nil {
			cp = &CurrencyPurchases{Currency: cur}
			byCur[cur] = cp
		}
		cp.Count += r.Cnt
		cp.Total += r.Total
	}

	// Notas de crédito: restan. No cuentan las anuladas ni las rechazadas por SUNAT.
	ncq := db.Model(&database.TenantSale{}).
		Where("tenant_sales.contact_id = ? AND tenant_sales.doc_type = ? AND tenant_sales.status NOT IN ? AND COALESCE(tenant_sales.billing_status, '') <> ?",
			contactID, salescope.DocTypeCreditNote, []string{"cancelled", "draft"}, "rejected")
	if branchID > 0 {
		ncq = ncq.Where("tenant_sales.branch_id = ?", branchID)
	}
	var ncRows []agg
	if err := ncq.
		Select("COALESCE(NULLIF(TRIM(tenant_sales.currency), ''), 'PEN') AS currency, COUNT(*) AS cnt, COALESCE(SUM(tenant_sales.total), 0) AS total").
		Group("COALESCE(NULLIF(TRIM(tenant_sales.currency), ''), 'PEN')").
		Scan(&ncRows).Error; err != nil {
		return nil, err
	}
	for _, r := range ncRows {
		cur := normCurrency(r.Currency)
		cp := byCur[cur]
		if cp == nil {
			cp = &CurrencyPurchases{Currency: cur}
			byCur[cur] = cp
		}
		cp.CreditNotes += r.Total
	}

	out := &PurchasesSummary{ByCurrency: []CurrencyPurchases{}}
	for _, cp := range byCur {
		if cp.Count > 0 {
			cp.AvgTicket = round2(cp.Total / float64(cp.Count))
		}
		cp.Total = round2(cp.Total)
		cp.CreditNotes = round2(cp.CreditNotes)
		cp.Net = round2(cp.Total - cp.CreditNotes)
		out.ByCurrency = append(out.ByCurrency, *cp)
	}
	sort.Slice(out.ByCurrency, func(i, j int) bool { return out.ByCurrency[i].Currency < out.ByCurrency[j].Currency })

	ref := func(order string) (*PurchaseRef, error) {
		var s database.TenantSale
		err := base().Order(order).Limit(1).Find(&s).Error
		if err != nil || s.ID == 0 {
			return nil, err
		}
		return &PurchaseRef{SaleID: s.ID, Number: s.Number, DocType: s.DocType, Date: s.IssueDate, Total: s.Total, Currency: normCurrency(s.Currency)}, nil
	}
	var err error
	if out.First, err = ref("tenant_sales.issue_date ASC, tenant_sales.id ASC"); err != nil {
		return nil, err
	}
	if out.Last, err = ref("tenant_sales.issue_date DESC, tenant_sales.id DESC"); err != nil {
		return nil, err
	}
	return out, nil
}

func round2(v float64) float64 {
	if v < 0 {
		return -float64(int64(-v*100+0.5)) / 100
	}
	return float64(int64(v*100+0.5)) / 100
}
