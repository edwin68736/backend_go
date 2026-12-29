package service

import (
	"encoding/json"
	"testing"

	salessvc "tukifac/internal/sales/service"
	"tukifac/pkg/database"
)

// Cada sucursal emite con su nombre comercial: se revisa el documento final que recibe el facturador (y el payload_json
// guardado) y los datos de impresión de una venta hecha por el flujo real del POS. Sin nombre propio sale el de la empresa.
func TestBranchTradeName_ComprobanteUsaElNombreDeSuSucursal(t *testing.T) {
	f := newRecipeFlow(t)
	var cfg database.TenantCompanyConfig
	must(t, f.db.First(&cfg).Error)
	north := database.TenantBranch{Name: "Norte", TradeName: "BODEGA DEL NORTE", Active: true}
	must(t, f.db.Create(&north).Error)

	emit := func(branchID uint) (sent, stored, printed, printedCompany string) {
		t.Helper()
		sale := f.quick(f.boletaSeries, item(f.burger, 1))
		must(t, f.db.Model(&database.TenantSale{}).Where("id = ?", sale.ID).Update("branch_id", branchID).Error)
		must(t, f.db.First(&sale, sale.ID).Error)
		n := len(f.sent)
		_, err := f.billing.emitInvoiceDocument(sale.ID, &cfg)
		must(t, err)
		sent, _ = f.sent[n]["company"].(map[string]any)["nombreComercial"].(string)
		var inv database.TenantInvoice
		must(t, f.db.Where("sale_id = ?", sale.ID).First(&inv).Error)
		var doc struct {
			Company struct{ NombreComercial, RazonSocial string }
		}
		must(t, json.Unmarshal([]byte(inv.PayloadJSON), &doc))
		pd, err := salessvc.BuildPrintData(f.db, sale, nil, nil, "")
		must(t, err)
		return sent, doc.Company.NombreComercial, pd.Company.TradeName, pd.Company.BusinessName
	}

	sent, stored, printed, razon := emit(north.ID)
	if sent != "BODEGA DEL NORTE" || stored != sent || printed != sent || razon != "EMPRESA SAC" {
		t.Fatalf("sucursal con nombre propio: enviado=%q guardado=%q impreso=%q razón=%q", sent, stored, printed, razon)
	}

	// La principal, sin nombre propio, sigue saliendo con el de la empresa.
	sent, stored, printed, _ = emit(1)
	if sent != "EMPRESA" || stored != sent || printed != sent {
		t.Fatalf("principal sin nombre propio: enviado=%q guardado=%q impreso=%q", sent, stored, printed)
	}

	// Sin nombre en la sucursal ni en la empresa: el XML lleva la razón social y el impreso no inventa nombre comercial.
	cfg.TradeName = ""
	must(t, f.db.Model(&database.TenantCompanyConfig{}).Where("id = ?", cfg.ID).Update("trade_name", "").Error)
	sent, stored, printed, _ = emit(1)
	if sent != "EMPRESA SAC" || stored != sent || printed != "" {
		t.Fatalf("sin nombre comercial: enviado=%q guardado=%q impreso=%q", sent, stored, printed)
	}

	// Una sucursal eliminada después sigue siendo la emisora de sus documentos.
	must(t, f.db.Delete(&database.TenantBranch{}, north.ID).Error)
	if got := database.BranchTradeName(f.db, north.ID, "EMPRESA"); got != "BODEGA DEL NORTE" {
		t.Fatalf("sucursal eliminada: %q", got)
	}
}

// Las notas de crédito salen con el nombre comercial de su sucursal.
func TestBranchTradeName_NotaDeCredito(t *testing.T) {
	db := setupNoteDocumentTestDB(t)
	must(t, db.AutoMigrate(&database.TenantBranch{}))
	svc := &BillingService{db: db}
	db.Create(&database.TenantCompanyConfig{RUC: "20123456789", BusinessName: "EMPRESA SAC", TradeName: "EMPRESA", Address: "Av. Test 123", Ubigeo: "150101", SunatEnabled: true, TaxRate: 18})
	must(t, db.Create(&database.TenantBranch{ID: 2, Name: "Norte", TradeName: "BODEGA DEL NORTE", Active: true}).Error)
	cid := uint(1)
	db.Create(&database.TenantContact{ID: cid, DocType: "RUC", DocNumber: "10193238314", BusinessName: "CLIENTE", Address: "Jr Actual 2", Ubigeo: "150101"})
	db.Create(&database.TenantDocumentSeries{ID: 1, BranchID: 2, Category: "nota_credito", SunatCode: "07", Series: "FC02", Active: true})
	nc := database.TenantSale{BranchID: 2, ContactID: &cid, SeriesID: 1, DocType: "NOTA_CREDITO", Series: "FC02", Correlative: 1, Number: "FC02-00000001",
		Subtotal: 100, TaxAmount: 18, Total: 118, Currency: "PEN", NoteReasonCode: "01", Notes: "x",
		ManualAffectedDocType: "01", ManualAffectedDocNumber: "F001-1"}
	must(t, db.Create(&nc).Error)
	db.Create(&database.TenantSaleItem{SaleID: nc.ID, Code: "P", Description: "Prod", Unit: "NIU", Quantity: 1, UnitPrice: 118, TaxRate: 18, IgvAffectationType: "10", Subtotal: 100, TaxAmount: 18, Total: 118})

	p, err := svc.buildNotePayload(nc.ID)
	must(t, err)
	if p.Company.NombreComercial != "BODEGA DEL NORTE" {
		t.Fatalf("NC: nombre comercial %q", p.Company.NombreComercial)
	}
}
