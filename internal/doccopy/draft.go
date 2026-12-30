// Package doccopy arma el borrador para «Duplicar» una cotización o una nota de venta: las líneas del documento original
// listas para cargarse en el formulario, con el precio de catálogo vigente y la lista de lo que no se puede copiar.
// Es de solo lectura: el documento nuevo se guarda por el mismo camino que uno escrito a mano (POST /quotations o /sales).
package doccopy

import (
	"errors"
	"regexp"
	"strings"
	"time"

	salessvc "tukifac/internal/sales/service"
	"tukifac/pkg/database"
	"tukifac/pkg/productbranch"
	"tukifac/pkg/supplies"
	"tukifac/pkg/tax"

	"gorm.io/gorm"
)

const (
	KindQuotation = "quotation"
	KindSale      = "sale"
)

// Draft borrador de un documento nuevo a partir de otro. No lleva número, fecha, pagos, series ni estado: son del nuevo.
type Draft struct {
	Source  Source    `json:"source"`
	Header  Header    `json:"header"`
	Items   []Item    `json:"items"`
	Skipped []Skipped `json:"skipped"`
}

type Source struct {
	Kind   string `json:"kind"`
	ID     uint   `json:"id"`
	Number string `json:"number"`
}

type Header struct {
	ContactID *uint `json:"contact_id"`
	// ContactMissing: el cliente del original ya no existe o está inactivo.
	ContactMissing      bool     `json:"contact_missing"`
	Currency            string   `json:"currency"`
	ExchangeRate        *float64 `json:"exchange_rate,omitempty"`
	Notes               string   `json:"notes"`
	ShowTermsConditions bool     `json:"show_terms_conditions"`
	GlobalDiscountMode  string   `json:"global_discount_mode,omitempty"`
	GlobalDiscountValue float64  `json:"global_discount_value"`
	PaymentMethodsJSON  string   `json:"payment_methods_json,omitempty"`
	// ValidityDays días de vigencia que tenía la cotización (se aplican desde la fecha nueva).
	ValidityDays     int  `json:"validity_days"`
	HadServiceCharge bool `json:"had_service_charge"`
}

// Item línea con la misma forma que una línea de cotización, más el precio vigente.
type Item struct {
	ProductID          *uint   `json:"product_id"`
	PresentationID     *uint   `json:"presentation_id,omitempty"`
	SaleUnitID         *uint   `json:"sale_unit_id,omitempty"`
	Code               string  `json:"code"`
	Description        string  `json:"description"`
	Unit               string  `json:"unit"`
	Quantity           float64 `json:"quantity"`
	UnitPrice          float64 `json:"unit_price"`
	Discount           float64 `json:"discount"`
	LineDiscountMode   string  `json:"line_discount_mode,omitempty"`
	LineDiscountValue  float64 `json:"line_discount_value"`
	IgvAffectationType string  `json:"igv_affectation_type"`
	PriceIncludesIgv   bool    `json:"price_includes_igv"`
	ModifiersJSON      string  `json:"modifiers_json"`
	ComboJSON          string  `json:"combo_json,omitempty"`
	ItemNote           string  `json:"item_note"`
	// CatalogPricePEN precio de catálogo vigente en soles; nil en líneas manuales, combos o si no se puede resolver.
	CatalogPricePEN *float64 `json:"catalog_price_pen"`
	// CatalogPriceIncludesIgv: si ese precio de catálogo ya incluye IGV (al usarlo, manda sobre la línea original).
	CatalogPriceIncludesIgv bool `json:"catalog_price_includes_igv,omitempty"`
	// PriceUnresolved: es un producto de catálogo cuyo precio vigente no se pudo calcular (p. ej. un extra retirado).
	PriceUnresolved bool `json:"price_unresolved,omitempty"`
}

type Skipped struct {
	Description string  `json:"description"`
	Quantity    float64 `json:"quantity"`
	Reason      string  `json:"reason"`
}

// FromQuotation borrador a partir de una cotización (en cualquier estado). branchID es la sucursal donde se creará el nuevo.
func FromQuotation(db *gorm.DB, id, branchID uint) (*Draft, error) {
	var q database.TenantQuotation
	if err := db.First(&q, id).Error; err != nil {
		return nil, errors.New("cotización no encontrada")
	}
	var rows []database.TenantQuotationItem
	if err := db.Where("quotation_id = ?", q.ID).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	d := &Draft{
		Source: Source{Kind: KindQuotation, ID: q.ID, Number: q.Number},
		Header: Header{
			Currency: q.Currency, ExchangeRate: q.ExchangeRate, Notes: q.Notes,
			ShowTermsConditions: q.ShowTermsConditions,
			GlobalDiscountMode:  q.GlobalDiscountMode, GlobalDiscountValue: q.GlobalDiscountValue,
			PaymentMethodsJSON: q.PaymentMethodsJSON,
		},
	}
	if q.ValidUntil != nil {
		if days := int(dateOnly(*q.ValidUntil).Sub(dateOnly(q.IssueDate)).Hours() / 24); days > 0 {
			d.Header.ValidityDays = days
		}
	}
	setContact(db, d, q.ContactID)
	for _, r := range rows {
		// Las series no se copian: pueden haberse vendido; la cotización no las exige.
		d.add(db, branchID, Item{
			ProductID: r.ProductID, PresentationID: r.PresentationID, SaleUnitID: r.SaleUnitID,
			Code: r.Code, Description: r.Description, Unit: r.Unit, Quantity: r.Quantity, UnitPrice: r.UnitPrice,
			Discount: r.Discount, LineDiscountMode: r.LineDiscountMode, LineDiscountValue: r.LineDiscountValue,
			IgvAffectationType: r.IgvAffectationType, PriceIncludesIgv: r.PriceIncludesIgv,
			ModifiersJSON: r.ModifiersJSON, ComboJSON: r.ComboJSON, ItemNote: r.ItemNote,
		})
	}
	return d, nil
}

var fromQuotationNote = regexp.MustCompile(`\s*\(Desde cotización #\d+\)`)

// FromSale borrador a partir de una nota de venta (vigente, anulada o ya convertida). El llamador comprueba que sea nota de
// venta y que el usuario pueda leerla.
func FromSale(db *gorm.DB, sale database.TenantSale, branchID uint) (*Draft, error) {
	var rows []database.TenantSaleItem
	if err := db.Where("sale_id = ?", sale.ID).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	d := &Draft{
		Source: Source{Kind: KindSale, ID: sale.ID, Number: sale.Number},
		Header: Header{
			Currency: sale.Currency, ExchangeRate: sale.ExchangeRate,
			Notes:              strings.TrimSpace(fromQuotationNote.ReplaceAllString(sale.Notes, "")),
			GlobalDiscountMode: sale.GlobalDiscountMode, GlobalDiscountValue: sale.GlobalDiscountValue,
			HadServiceCharge: sale.ServiceChargeAmount > 0,
		},
	}
	var profile database.TenantSaleFiscalProfile
	if err := db.Where("sale_id = ?", sale.ID).Limit(1).Find(&profile).Error; err == nil {
		d.Header.ShowTermsConditions = profile.ShowTermsConditions
	}
	setContact(db, d, sale.ContactID)
	taxCfg := tax.LoadFromDB(db)
	for _, r := range rows {
		it := Item{
			ProductID: r.ProductID, PresentationID: r.PresentationID, SaleUnitID: r.SaleUnitID,
			Code: r.Code, Description: r.Description, Unit: r.Unit, Quantity: r.Quantity, UnitPrice: r.UnitPrice,
			IgvAffectationType: r.IgvAffectationType,
			PriceIncludesIgv:   salessvc.InferPriceIncludesIgv(db, r, taxCfg),
			ModifiersJSON:      r.ModifiersJSON, ItemNote: r.ItemNote,
		}
		// La venta guarda en Discount la línea MÁS su parte del descuento global. Con descuentos estructurados se copia solo el de
		// la línea (base imponible) y el global va en la cabecera; copiar Discount aplicaría el global dos veces.
		switch {
		case r.LineDiscountSubtotal > 0:
			it.LineDiscountMode, it.LineDiscountValue = "amount", r.LineDiscountSubtotal
		case sale.GlobalDiscountMode == "" && r.GlobalDiscountSubtotal == 0:
			it.Discount = r.Discount
		}
		if p, ok := findProduct(db, r.ProductID); ok {
			// La nota no guarda la elección del combo ni deja elegir series aquí: se agregan de nuevo.
			if p.HasCombo {
				d.skip(it, "es un combo: agréguelo de nuevo para elegir sus opciones")
				continue
			}
			if p.ManageSeries && !strings.EqualFold(p.Type, "service") {
				d.skip(it, "lleva números de serie: agréguelo de nuevo para elegirlos")
				continue
			}
		}
		d.add(db, branchID, it)
	}
	return d, nil
}

func (d *Draft) skip(it Item, reason string) {
	d.Skipped = append(d.Skipped, Skipped{Description: it.Description, Quantity: it.Quantity, Reason: reason})
}

// add agrega la línea si su producto sigue vendiéndose en la sucursal, con el precio vigente.
func (d *Draft) add(db *gorm.DB, branchID uint, it Item) {
	if it.ProductID == nil || *it.ProductID == 0 {
		d.Items = append(d.Items, it)
		return
	}
	p, ok := findProduct(db, it.ProductID)
	switch {
	case !ok:
		d.skip(it, "el producto ya no existe")
		return
	case !p.Active:
		d.skip(it, "el producto está inactivo")
		return
	case supplies.Reject(db, p.ID) != nil:
		d.skip(it, "ahora es un insumo y no se vende")
		return
	}
	if available, err := productbranch.IsAvailable(db, p.ID, branchID); err == nil && !available {
		d.skip(it, "no se vende en esta sucursal")
		return
	}
	if it.SaleUnitID != nil && *it.SaleUnitID > 0 {
		var n int64
		db.Model(&database.TenantProductSaleUnit{}).Where("id = ? AND product_id = ? AND active = ?", *it.SaleUnitID, p.ID, true).Count(&n)
		if n == 0 {
			d.skip(it, "la unidad de venta ya no está disponible")
			return
		}
	}
	if it.PresentationID != nil && *it.PresentationID > 0 {
		var n int64
		db.Model(&database.TenantProductPresentation{}).Where("id = ? AND product_id = ? AND active = ?", *it.PresentationID, p.ID, true).Count(&n)
		if n == 0 {
			d.skip(it, "la presentación ya no está disponible")
			return
		}
	}
	if !p.HasCombo {
		price, err := salessvc.CurrentCatalogPrice(db, branchID, p, salessvc.SaleItemInput{
			ProductID: it.ProductID, PresentationID: it.PresentationID, SaleUnitID: it.SaleUnitID,
			Description: it.Description, ModifiersJSON: it.ModifiersJSON,
		})
		if err != nil || price <= 0 {
			it.PriceUnresolved = true
		} else {
			it.CatalogPricePEN = &price
			it.CatalogPriceIncludesIgv = p.PriceIncludesIgv
		}
	}
	d.Items = append(d.Items, it)
}

func findProduct(db *gorm.DB, id *uint) (database.TenantProduct, bool) {
	var p database.TenantProduct
	if id == nil || *id == 0 {
		return p, false
	}
	res := db.Where("id = ?", *id).Limit(1).Find(&p)
	return p, res.Error == nil && res.RowsAffected > 0
}

func setContact(db *gorm.DB, d *Draft, id *uint) {
	if id == nil || *id == 0 {
		return
	}
	var c database.TenantContact
	res := db.Select("id", "active").Where("id = ?", *id).Limit(1).Find(&c)
	if res.Error != nil || res.RowsAffected == 0 || !c.Active {
		d.Header.ContactMissing = true
		return
	}
	cid := *id
	d.Header.ContactID = &cid
}

func dateOnly(t time.Time) time.Time {
	y, m, day := t.Date()
	return time.Date(y, m, day, 0, 0, 0, 0, time.UTC)
}
