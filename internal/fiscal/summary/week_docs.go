package summary

import (
	"fmt"
	"time"

	"gorm.io/gorm"

	"tukifac/pkg/database"
)

// WeekDoc un comprobante de la lista de la felicitación semanal.
type WeekDoc struct {
	DocCode   string    `json:"doc_code"`
	Series    string    `json:"series"`
	Number    uint      `json:"number"`
	IssueDate time.Time `json:"issue_date"`
	Customer  string    `json:"customer"`
	Currency  string    `json:"currency"`
	Total     float64   `json:"total"`
	Status    string    `json:"status"`
	Voided    bool      `json:"voided"`
}

// WeekDocs resumen por tipo y una página de comprobantes.
type WeekDocs struct {
	Total   int            `json:"total"`
	ByType  map[string]int `json:"by_type"`
	Page    int            `json:"page"`
	PerPage int            `json:"per_page"`
	Items   []WeekDoc      `json:"items"`
}

// DocumentsSince lista los comprobantes emitidos desde `from`, con el mismo universo que CountSince: primero las ventas
// y notas (de la más reciente a la más antigua) y al final las guías. `db` llega acotada a las sucursales del usuario.
func DocumentsSince(db *gorm.DB, from string, page, perPage int) (WeekDocs, error) {
	if page < 1 {
		page = 1
	}
	res := WeekDocs{ByType: map[string]int{}, Page: page, PerPage: perPage, Items: []WeekDoc{}}

	sales := func() *gorm.DB {
		return db.Model(&database.TenantSale{}).
			Joins("JOIN tenant_document_series ds ON ds.id = tenant_sales.series_id").
			Where("ds.sunat_code IN ? AND tenant_sales.issue_date >= ?", saleDocCodes, from)
	}
	hasDespatches := db.Migrator().HasTable("tenant_despatches")
	despatches := func() *gorm.DB {
		return db.Model(&database.TenantDespatch{}).
			Joins("JOIN tenant_document_series ds ON ds.id = tenant_despatches.series_id").
			Where("ds.sunat_code IN ? AND tenant_despatches.issue_date >= ?", despatchDocCodes, from)
	}

	type typeCount struct {
		DocCode string
		Cnt     int
	}
	count := func(q *gorm.DB) (int, error) {
		var rows []typeCount
		if err := q.Select("ds.sunat_code AS doc_code, COUNT(*) AS cnt").Group("ds.sunat_code").Scan(&rows).Error; err != nil {
			return 0, err
		}
		n := 0
		for _, r := range rows {
			res.ByType[r.DocCode] += r.Cnt
			n += r.Cnt
		}
		return n, nil
	}
	nSales, err := count(sales())
	if err != nil {
		return res, fmt.Errorf("ventas: %w", err)
	}
	nDespatches := 0
	if hasDespatches {
		if nDespatches, err = count(despatches()); err != nil {
			return res, fmt.Errorf("guías: %w", err)
		}
	}
	res.Total = nSales + nDespatches

	offset := (page - 1) * perPage
	if offset < nSales {
		var rows []struct {
			DocCode       string
			Series        string
			Correlative   uint
			IssueDate     time.Time
			Customer      string
			Currency      string
			Total         float64
			BillingStatus string
			Status        string
		}
		err := sales().
			Joins("LEFT JOIN tenant_contacts ct ON ct.id = tenant_sales.contact_id").
			Select(`ds.sunat_code AS doc_code, tenant_sales.series, tenant_sales.correlative, tenant_sales.issue_date,
				COALESCE(ct.business_name,'') AS customer, tenant_sales.currency, tenant_sales.total,
				tenant_sales.billing_status, tenant_sales.status`).
			Order("tenant_sales.issue_date DESC, tenant_sales.id DESC").
			Limit(perPage).Offset(offset).Scan(&rows).Error
		if err != nil {
			return res, fmt.Errorf("ventas: %w", err)
		}
		for _, r := range rows {
			res.Items = append(res.Items, WeekDoc{
				DocCode: r.DocCode, Series: r.Series, Number: r.Correlative, IssueDate: r.IssueDate, Customer: r.Customer,
				Currency: r.Currency, Total: r.Total, Status: r.BillingStatus, Voided: r.Status == "cancelled",
			})
		}
	}
	if rest := perPage - len(res.Items); rest > 0 && nDespatches > 0 {
		var rows []struct {
			DocCode     string
			Series      string
			Correlative uint
			IssueDate   time.Time
			Status      string
		}
		err := despatches().
			Select("ds.sunat_code AS doc_code, tenant_despatches.series, tenant_despatches.correlative, tenant_despatches.issue_date, tenant_despatches.status").
			Order("tenant_despatches.issue_date DESC, tenant_despatches.id DESC").
			Limit(rest).Offset(max(offset-nSales, 0)).Scan(&rows).Error
		if err != nil {
			return res, fmt.Errorf("guías: %w", err)
		}
		for _, r := range rows {
			res.Items = append(res.Items, WeekDoc{
				DocCode: r.DocCode, Series: r.Series, Number: r.Correlative, IssueDate: r.IssueDate, Status: r.Status,
			})
		}
	}
	return res, nil
}
