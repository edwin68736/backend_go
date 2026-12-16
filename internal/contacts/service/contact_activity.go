package service

import (
	"strings"
	"time"

	"tukifac/pkg/database"
	"tukifac/pkg/paymentcondition"
	"tukifac/pkg/salescope"
	sunatpre "tukifac/pkg/sunat/prepayment"
	"tukifac/pkg/taxpayment"

	"gorm.io/gorm"
)

type PaymentRow struct {
	Date       time.Time `json:"date"`
	SaleID     uint      `json:"sale_id"`
	SaleNumber string    `json:"sale_number"`
	Method     string    `json:"method"`
	Amount     float64   `json:"amount"`
	Currency   string    `json:"currency"`
	Reference  string    `json:"reference"`
}

type VoucherRow struct {
	SaleID   uint    `json:"sale_id"`
	Number   string  `json:"number"`
	Balance  float64 `json:"balance"`
	Original float64 `json:"original"`
	Currency string  `json:"currency"`
}

type QuotationRow struct {
	ID         uint       `json:"id"`
	Number     string     `json:"number"`
	IssueDate  time.Time  `json:"issue_date"`
	ValidUntil *time.Time `json:"valid_until,omitempty"`
	Total      float64    `json:"total"`
	Currency   string     `json:"currency"`
	Status     string     `json:"status"`
}

type DespatchRow struct {
	ID        uint      `json:"id"`
	Number    string    `json:"number"`
	IssueDate time.Time `json:"issue_date"`
	Status    string    `json:"status"`
	SaleID    *uint     `json:"sale_id,omitempty"`
}

type TopProductRow struct {
	ProductID   *uint     `json:"product_id,omitempty"`
	Description string    `json:"description"`
	Unit        string    `json:"unit"`
	Quantity    float64   `json:"quantity"`
	Purchases   int64     `json:"purchases"`
	LastDate    time.Time `json:"last_date"`
}

// PaymentsFor lista los últimos pagos recibidos de ventas del cliente (sin el «pago» a crédito ni la detracción, que no son dinero
// que entró del cliente). Ventas anuladas fuera.
func PaymentsFor(db *gorm.DB, contactID, branchID uint, limit int) ([]PaymentRow, error) {
	type r struct {
		CreatedAt time.Time
		SaleID    uint
		Number    string
		Method    string
		Amount    float64
		Currency  string
		Reference string
	}
	q := db.Table("tenant_sale_payments p").
		Select("p.created_at, p.sale_id, s.number, p.method, p.amount, s.currency, p.reference").
		Joins("JOIN tenant_sales s ON s.id = p.sale_id AND s.deleted_at IS NULL").
		Where("s.contact_id = ? AND s.status NOT IN ?", contactID, []string{"cancelled", "draft"})
	if branchID > 0 {
		q = q.Where("s.branch_id = ?", branchID)
	}
	var rows []r
	if err := q.Order("p.created_at DESC, p.id DESC").Limit(limit * 4).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := []PaymentRow{}
	for _, x := range rows {
		if taxpayment.IsDetractionCode(x.Method) || paymentcondition.IsCreditCode(x.Method) {
			continue
		}
		out = append(out, PaymentRow{Date: x.CreatedAt, SaleID: x.SaleID, SaleNumber: x.Number, Method: x.Method, Amount: x.Amount, Currency: normCurrency(x.Currency), Reference: x.Reference})
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// OpenVouchersFor anticipos abiertos del cliente (saldo a favor).
func OpenVouchersFor(db *gorm.DB, contactID uint) ([]VoucherRow, error) {
	var rows []database.TenantSalePrepaymentVoucher
	err := db.
		Joins("JOIN tenant_sales ON tenant_sales.id = tenant_sale_prepayment_vouchers.sale_id").
		Where("tenant_sale_prepayment_vouchers.status = ? AND tenant_sale_prepayment_vouchers.balance_amount > ?", sunatpre.StatusOpen, 0.009).
		Where("tenant_sales.status <> ?", "cancelled").
		Where("(tenant_sale_prepayment_vouchers.contact_id = ? OR (tenant_sale_prepayment_vouchers.contact_id IS NULL AND tenant_sales.contact_id = ?))", contactID, contactID).
		Order("tenant_sale_prepayment_vouchers.sale_id DESC").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := []VoucherRow{}
	for _, v := range rows {
		out = append(out, VoucherRow{SaleID: v.SaleID, Number: v.DocumentNumber, Balance: v.BalanceAmount, Original: v.OriginalAmount, Currency: normCurrency(v.Currency)})
	}
	return out, nil
}

func QuotationsFor(db *gorm.DB, contactID, branchID uint, limit int) ([]QuotationRow, error) {
	q := db.Model(&database.TenantQuotation{}).Where("contact_id = ?", contactID)
	if branchID > 0 {
		q = q.Where("branch_id = ?", branchID)
	}
	var rows []database.TenantQuotation
	if err := q.Order("issue_date DESC, id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := []QuotationRow{}
	for _, x := range rows {
		out = append(out, QuotationRow{ID: x.ID, Number: x.Number, IssueDate: x.IssueDate, ValidUntil: x.ValidUntil, Total: x.Total, Currency: normCurrency(x.Currency), Status: x.Status})
	}
	return out, nil
}

// DespatchesFor guías de remisión del cliente. La guía no guarda contact_id: se llega por la venta (sale_id) a la que pertenece.
func DespatchesFor(db *gorm.DB, contactID, branchID uint, limit int) ([]DespatchRow, error) {
	q := db.Model(&database.TenantDespatch{}).
		Joins("JOIN tenant_sales s ON s.id = tenant_despatches.sale_id").
		Where("s.contact_id = ? AND s.status <> ?", contactID, "cancelled")
	if branchID > 0 {
		q = q.Where("tenant_despatches.branch_id = ?", branchID)
	}
	var rows []database.TenantDespatch
	if err := q.Order("tenant_despatches.issue_date DESC, tenant_despatches.id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := []DespatchRow{}
	for _, x := range rows {
		out = append(out, DespatchRow{ID: x.ID, Number: strings.TrimSpace(x.Series) + "-" + itoa(x.Correlative), IssueDate: x.IssueDate, Status: x.Status, SaleID: x.SaleID})
	}
	return out, nil
}

// TopProductsFor productos más comprados (por veces comprado y luego cantidad). Mismas reglas de compra que PurchasesFor.
func TopProductsFor(db *gorm.DB, contactID, branchID uint, limit int) ([]TopProductRow, error) {
	type r struct {
		ProductID   *uint
		Description string
		Unit        string
		Quantity    float64
		Purchases   int64
		LastDate    string
	}
	q := salescope.EmittedSalesNoNotes(db.Table("tenant_sale_items i").
		Joins("JOIN tenant_sales tenant_sales ON tenant_sales.id = i.sale_id AND tenant_sales.deleted_at IS NULL")).
		Where("tenant_sales.contact_id = ? AND tenant_sales.status NOT IN ?", contactID, []string{"cancelled", "draft"})
	if branchID > 0 {
		q = q.Where("tenant_sales.branch_id = ?", branchID)
	}
	var rows []r
	if err := q.Select("i.product_id, i.description, MAX(i.unit) AS unit, SUM(i.quantity) AS quantity, COUNT(DISTINCT i.sale_id) AS purchases, MAX(tenant_sales.issue_date) AS last_date").
		Group("i.product_id, i.description").
		Order("purchases DESC, quantity DESC").Limit(limit).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := []TopProductRow{}
	for _, x := range rows {
		out = append(out, TopProductRow{ProductID: x.ProductID, Description: x.Description, Unit: x.Unit, Quantity: x.Quantity, Purchases: x.Purchases, LastDate: parseAnyTime(x.LastDate)})
	}
	return out, nil
}

func itoa(v uint) string {
	if v == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	return string(b[i:])
}

func parseAnyTime(s string) time.Time {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05Z07:00", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}
