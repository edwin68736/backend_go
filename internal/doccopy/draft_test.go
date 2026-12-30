package doccopy_test

import (
	"fmt"
	"math"
	"testing"
	"time"

	"tukifac/internal/doccopy"
	quotationsvc "tukifac/internal/quotations/service"
	salessvc "tukifac/internal/sales/service"
	"tukifac/pkg/database"
	"tukifac/pkg/tax"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

type env struct {
	db                        *gorm.DB
	quoteSer, nvSer, contact  uint
	igv, sinIgv, combo, serie database.TenantProduct
}

func newEnv(t *testing.T) env {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []any{
		&database.TenantCompanyConfig{}, &database.TenantDocumentSeries{}, &database.TenantContact{},
		&database.TenantSale{}, &database.TenantSaleItem{}, &database.TenantSalePayment{},
		&database.TenantCashSession{}, &database.TenantPaymentMethod{}, &database.TenantProduct{},
		&database.TenantBranch{}, &database.TenantProductStock{}, &database.TenantStockMovement{},
		&database.TenantInventoryOperationType{}, &database.TenantQuotation{}, &database.TenantQuotationItem{},
		&database.TenantProductBranchPrice{}, &database.TenantProductSaleUnit{}, &database.TenantProductPresentation{},
		&database.TenantSaleFiscalProfile{},
	} {
		if err := db.AutoMigrate(m); err != nil {
			t.Fatal(err)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Create(&database.TenantCompanyConfig{ID: 1, SunatEnabled: true, TaxRate: 18}).Error)
	must(database.SeedInventoryOperationTypes(db))
	must(db.Create(&database.TenantPaymentMethod{Code: "cash", Name: "Efectivo", IsSystem: true, Active: true}).Error)
	must(db.Create(&database.TenantCashSession{BranchID: 1, UserID: 1, OpenedBy: 1, Status: "open", OpenedAt: time.Now()}).Error)
	must(db.Create(&database.TenantBranch{ID: 1, Name: "Principal", IsMain: true, Active: true}).Error)
	qs := database.TenantDocumentSeries{BranchID: 1, DocType: "Cotización", Category: "cotizacion", Series: "COT1", Correlative: 1, Active: true}
	nv := database.TenantDocumentSeries{BranchID: 1, DocType: "NOTA_VENTA", SunatCode: "00", Category: "venta", Series: "NV01", Correlative: 1, Active: true}
	must(db.Create(&qs).Error)
	must(db.Create(&nv).Error)
	c := database.TenantContact{Type: "customer", DocType: "6", DocNumber: "10726187938", BusinessName: "Cliente", Active: true}
	must(db.Create(&c).Error)
	e := env{db: db, quoteSer: qs.ID, nvSer: nv.ID, contact: c.ID}
	product := func(code string, price float64, includes bool, o func(*database.TenantProduct)) database.TenantProduct {
		p := database.TenantProduct{Code: code, Name: code, Type: "service", Unit: "ZZ", SalePrice: price, IgvAffectationType: "10", PriceIncludesIgv: includes, BranchID: 1, Active: true}
		if o != nil {
			o(&p)
		}
		must(db.Create(&p).Error)
		must(db.Model(&p).Update("price_includes_igv", includes).Error)
		return p
	}
	e.igv = product("IGV", 118, true, nil)
	e.sinIgv = product("NETO", 50, false, nil)
	e.combo = product("COMBO", 30, true, func(p *database.TenantProduct) { p.HasCombo = true })
	e.serie = product("SERIE", 40, true, func(p *database.TenantProduct) { p.Type = "product"; p.ManageSeries = true })
	return e
}

// lines las dos líneas con descuento de línea (una con IGV incluido y otra sin) que usan los tests.
func (e env) lines() []quotationsvc.QuotationItemInput {
	return []quotationsvc.QuotationItemInput{
		{ProductID: &e.igv.ID, Code: "IGV", Description: "IGV", Unit: "ZZ", Quantity: 2, UnitPrice: 118, IgvAffectationType: "10", PriceIncludesIgv: true, LineDiscountMode: "amount", LineDiscountValue: 10},
		{ProductID: &e.sinIgv.ID, Code: "NETO", Description: "NETO", Unit: "ZZ", Quantity: 3, UnitPrice: 50, IgvAffectationType: "10", PriceIncludesIgv: false},
	}
}

// resave guarda el borrador como cotización nueva, como lo haría el formulario sin tocar nada.
func (e env) resave(t *testing.T, d *doccopy.Draft) *database.TenantQuotation {
	t.Helper()
	items := make([]quotationsvc.QuotationItemInput, 0, len(d.Items))
	for _, it := range d.Items {
		items = append(items, quotationsvc.QuotationItemInput{
			ProductID: it.ProductID, Code: it.Code, Description: it.Description, Unit: it.Unit, Quantity: it.Quantity,
			UnitPrice: it.UnitPrice, Discount: it.Discount, LineDiscountMode: it.LineDiscountMode, LineDiscountValue: it.LineDiscountValue,
			IgvAffectationType: it.IgvAffectationType, PriceIncludesIgv: it.PriceIncludesIgv,
		})
	}
	q, err := quotationsvc.NewQuotationService(e.db).Create(quotationsvc.CreateQuotationInput{
		BranchID: 1, UserID: 1, SeriesID: e.quoteSer, ContactID: d.Header.ContactID, IssueDate: time.Now(), Currency: "PEN",
		GlobalDiscountMode: d.Header.GlobalDiscountMode, GlobalDiscountValue: d.Header.GlobalDiscountValue,
		Items: items, TaxConfig: tax.DefaultConfig(), UserCanOverridePrice: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.011 }

func TestFromQuotation_ResaveKeepsTotals(t *testing.T) {
	e := newEnv(t)
	until := time.Now().AddDate(0, 0, 15)
	orig, err := quotationsvc.NewQuotationService(e.db).Create(quotationsvc.CreateQuotationInput{
		BranchID: 1, UserID: 1, SeriesID: e.quoteSer, ContactID: &e.contact, IssueDate: time.Now(), ValidUntil: &until, Currency: "PEN",
		GlobalDiscountMode: "percent", GlobalDiscountValue: 5, Items: e.lines(), TaxConfig: tax.DefaultConfig(),
	})
	if err != nil {
		t.Fatal(err)
	}
	e.db.Model(&e.igv).Update("sale_price", 130)

	d, err := doccopy.FromQuotation(e.db, orig.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Items) != 2 || len(d.Skipped) != 0 || d.Header.ValidityDays != 15 || d.Header.ContactID == nil {
		t.Fatalf("borrador: %+v", d)
	}
	if d.Items[0].UnitPrice != 118 || d.Items[0].CatalogPricePEN == nil || *d.Items[0].CatalogPricePEN != 130 {
		t.Fatalf("debe conservar el precio original e informar el vigente: %+v", d.Items[0])
	}
	got := e.resave(t, d)
	if got.ID == orig.ID || got.Number == orig.Number || !near(got.Total, orig.Total) || !near(got.TaxAmount, orig.TaxAmount) {
		t.Fatalf("copia %s %.2f/%.2f, original %s %.2f/%.2f", got.Number, got.Total, got.TaxAmount, orig.Number, orig.Total, orig.TaxAmount)
	}
}

// La nota de venta se crea con el servicio real de ventas y la copia, guardada sin tocar, debe valer lo mismo: cubre IGV
// incluido / no incluido (no se guarda en la línea) y que el descuento global no se aplique dos veces.
func TestFromSale_ResaveKeepsTotals(t *testing.T) {
	for _, global := range []float64{0, 10} {
		t.Run(fmt.Sprint("global", global), func(t *testing.T) {
			e := newEnv(t)
			items := make([]salessvc.SaleItemInput, 0)
			for _, l := range e.lines() {
				items = append(items, salessvc.SaleItemInput{
					ProductID: l.ProductID, Code: l.Code, Description: l.Description, Unit: l.Unit, Quantity: l.Quantity, UnitPrice: l.UnitPrice,
					IgvAffectationType: l.IgvAffectationType, PriceIncludesIgv: l.PriceIncludesIgv,
					LineDiscountMode: l.LineDiscountMode, LineDiscountValue: l.LineDiscountValue,
				})
			}
			mode := ""
			if global > 0 {
				mode = "percent"
			}
			session := uint(1)
			sale, err := salessvc.NewSaleService(e.db).Create(salessvc.CreateSaleInput{
				BranchID: 1, UserID: 1, ContactID: &e.contact, SeriesID: e.nvSer, DocType: "NOTA_VENTA", IssueDate: time.Now(),
				Currency: "PEN", CashSessionID: &session, Items: items, Notes: "entregar hoy (Desde cotización #7)",
				GlobalDiscountMode: mode, GlobalDiscountValue: global,
				Payments: []salessvc.PaymentInput{{Method: "cash", Amount: 1000}},
			})
			if err != nil {
				t.Fatal(err)
			}
			d, err := doccopy.FromSale(e.db, *sale, 1)
			if err != nil {
				t.Fatal(err)
			}
			if d.Header.Notes != "entregar hoy" || len(d.Items) != 2 || !d.Items[0].PriceIncludesIgv || d.Items[1].PriceIncludesIgv {
				t.Fatalf("borrador: %+v", d)
			}
			got := e.resave(t, d)
			if !near(got.Total, sale.Total) || !near(got.TaxAmount, sale.TaxAmount) {
				t.Fatalf("copia %.2f/%.2f, original %.2f/%.2f", got.Total, got.TaxAmount, sale.Total, sale.TaxAmount)
			}
		})
	}
}

func TestFromSale_SkipsWhatCannotBeCopied(t *testing.T) {
	e := newEnv(t)
	sale := database.TenantSale{BranchID: 1, UserID: 1, SeriesID: e.nvSer, DocType: "NOTA_VENTA", Series: "NV01", Number: "NV01-1", IssueDate: time.Now(), ContactID: &e.contact, Currency: "PEN"}
	if err := e.db.Create(&sale).Error; err != nil {
		t.Fatal(err)
	}
	gone := uint(999999)
	for _, p := range []*uint{&e.combo.ID, &e.serie.ID, &e.igv.ID, &gone, nil} {
		if err := e.db.Create(&database.TenantSaleItem{SaleID: sale.ID, ProductID: p, Description: "x", Quantity: 1, UnitPrice: 10, Total: 10}).Error; err != nil {
			t.Fatal(err)
		}
	}
	e.db.Model(&e.igv).Update("active", false)
	e.db.Model(&database.TenantContact{}).Where("id = ?", e.contact).Update("active", false)

	d, err := doccopy.FromSale(e.db, sale, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Items) != 1 || d.Items[0].ProductID != nil || len(d.Skipped) != 4 || !d.Header.ContactMissing || d.Header.ContactID != nil {
		t.Fatalf("esperado solo la línea manual: %+v", d)
	}
}
