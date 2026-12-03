package service

import (
	"encoding/json"
	"testing"
	"time"

	"tukifac/pkg/database"
)

// clientOf extrae el bloque client del documento que recibió el facturador.
func clientOf(t *testing.T, doc map[string]any) map[string]any {
	t.Helper()
	c, ok := doc["client"].(map[string]any)
	if !ok {
		b, _ := json.Marshal(doc)
		t.Fatalf("el documento no trae client: %s", b)
	}
	return c
}

func addrLine(c map[string]any) string {
	a, ok := c["address"].(map[string]any)
	if !ok {
		return "<sin dirección>"
	}
	return a["direccion"].(string) + "|" + a["ubigueo"].(string)
}

// Regla F0: una venta emitida por el flujo real (POS → SaleService.Create → emisión) envía la dirección del cliente del momento de
// emitir; si después se edita o se borra la dirección del cliente, el REENVÍO (barrido, manual, cola) manda la misma. Se verifica
// sobre el documento final que recibe el facturador (payload_json guardado y lo enviado), no sobre el veredicto.
func TestFrozenClientAddress_ReenvioNoCambiaConEdicionNiBorradoDelContacto(t *testing.T) {
	f := newRecipeFlow(t)
	var cfg database.TenantCompanyConfig
	must(t, f.db.First(&cfg).Error)
	// Cliente con RUC (los de la receta son genéricos): dirección y ubigeo reales del catálogo.
	c := database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "20100070970", BusinessName: "CLIENTE SAC",
		Address: "Av. Original 100", Ubigeo: "150101", Active: true}
	must(t, f.db.Create(&c).Error)
	must(t, database.SetContactPrimaryAddress(f.db, c.ID, c.Address, c.Ubigeo, ""))
	f.contact = c.ID

	sale := f.quick(f.boletaSeries, item(f.burger, 1))
	n := len(f.sent)
	_, err := f.billing.emitInvoiceDocument(sale.ID, &cfg)
	must(t, err)
	first := clientOf(t, f.sent[n])
	if got := addrLine(first); got != "Av. Original 100|150101" {
		t.Fatalf("primer envío: dirección %q", got)
	}
	var inv database.TenantInvoice
	must(t, f.db.Where("sale_id = ?", sale.ID).First(&inv).Error)
	var stored struct{ Client map[string]any }
	must(t, json.Unmarshal([]byte(inv.PayloadJSON), &stored))
	if got := addrLine(stored.Client); got != "Av. Original 100|150101" {
		t.Fatalf("payload_json guardado: dirección %q", got)
	}

	// 1) Se edita la dirección del cliente (y se le deja un ubigeo que ni existe en el catálogo).
	must(t, database.SetContactPrimaryAddress(f.db, c.ID, "Av. Nueva 999", "999999", ""))
	_, err = f.billing.emitInvoiceDocument(sale.ID, &cfg)
	must(t, err)
	if got := addrLine(clientOf(t, f.sent[n+1])); got != "Av. Original 100|150101" {
		t.Fatalf("reenvío tras editar el cliente: dirección %q (debía ser la original)", got)
	}

	// 2) Se borra el cliente.
	must(t, f.db.Delete(&database.TenantContact{}, c.ID).Error)
	_, err = f.billing.emitInvoiceDocument(sale.ID, &cfg)
	if err == nil {
		// Con el contacto borrado la emisión exige cliente (comportamiento previo, no parte de F0): no debe haber enviado otra dirección.
		if got := addrLine(clientOf(t, f.sent[len(f.sent)-1])); got != "Av. Original 100|150101" {
			t.Fatalf("reenvío tras borrar el cliente: dirección %q", got)
		}
	}

	// 3) Una venta NUEVA al mismo cliente (restaurado) sí toma la dirección actual.
	must(t, f.db.Unscoped().Model(&database.TenantContact{}).Where("id = ?", c.ID).Update("deleted_at", nil).Error)
	must(t, database.SetContactPrimaryAddress(f.db, c.ID, "Av. Nueva 999", "150101", ""))
	sale2 := f.quick(f.boletaSeries, item(f.burger, 1))
	m := len(f.sent)
	_, err = f.billing.emitInvoiceDocument(sale2.ID, &cfg)
	must(t, err)
	if got := addrLine(clientOf(t, f.sent[m])); got != "Av. Nueva 999|150101" {
		t.Fatalf("venta nueva: dirección %q (debía ser la actual)", got)
	}
}

// Si el comprobante fue rechazado por SUNAT, la corrección (reissue) o el reenvío tras rechazo toman los datos actuales; y si el
// cliente de la venta cambió, no se arrastra la dirección del cliente anterior.
func TestFrozenClientAddress_NoCongelaEnRechazoNiConOtroCliente(t *testing.T) {
	f := newRecipeFlow(t)
	var cfg database.TenantCompanyConfig
	must(t, f.db.First(&cfg).Error)
	c := database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "20100070970", BusinessName: "CLIENTE SAC",
		Address: "Av. Original 100", Ubigeo: "150101", Active: true}
	must(t, f.db.Create(&c).Error)
	must(t, database.SetContactPrimaryAddress(f.db, c.ID, c.Address, c.Ubigeo, ""))
	f.contact = c.ID
	sale := f.quick(f.boletaSeries, item(f.burger, 1))
	n := len(f.sent)
	_, err := f.billing.emitInvoiceDocument(sale.ID, &cfg)
	must(t, err)
	must(t, database.SetContactPrimaryAddress(f.db, c.ID, "Av. Corregida 5", "150101", ""))

	// Rechazado: se arma de nuevo con el contacto vivo.
	must(t, f.db.Model(&database.TenantInvoice{}).Where("sale_id = ?", sale.ID).Update("sunat_status", "rejected").Error)
	_, err = f.billing.emitInvoiceDocument(sale.ID, &cfg)
	must(t, err)
	if got := addrLine(clientOf(t, f.sent[n+1])); got != "Av. Corregida 5|150101" {
		t.Fatalf("tras rechazo: dirección %q", got)
	}

	// reissueMode: toma los datos actuales aunque el estado no sea rechazado.
	must(t, f.db.Model(&database.TenantInvoice{}).Where("sale_id = ?", sale.ID).Update("sunat_status", "error").Error)
	must(t, database.SetContactPrimaryAddress(f.db, c.ID, "Av. Reissue 7", "150101", ""))
	f.billing.reissueMode = true
	_, err = f.billing.emitInvoiceDocument(sale.ID, &cfg)
	f.billing.reissueMode = false
	must(t, err)
	if got := addrLine(clientOf(t, f.sent[n+2])); got != "Av. Reissue 7|150101" {
		t.Fatalf("reissue: dirección %q", got)
	}

	// Otro cliente en la misma venta: no se arrastra la dirección del anterior.
	other := database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "20131312955", BusinessName: "OTRO SAC",
		Address: "Jr. Otro 1", Ubigeo: "150101", Active: true}
	must(t, f.db.Create(&other).Error)
	must(t, database.SetContactPrimaryAddress(f.db, other.ID, other.Address, other.Ubigeo, ""))
	must(t, f.db.Model(&database.TenantSale{}).Where("id = ?", sale.ID).Update("contact_id", other.ID).Error)
	_, err = f.billing.emitInvoiceDocument(sale.ID, &cfg)
	must(t, err)
	if got := addrLine(clientOf(t, f.sent[n+3])); got != "Jr. Otro 1|150101" {
		t.Fatalf("otro cliente: dirección %q", got)
	}
}

// NC/ND: tras un error técnico se regenera el payload, pero con la dirección del envío anterior; tras un rechazo, con la actual.
func TestFrozenClientAddress_NotaEnErrorConservaDireccionYRechazadaTomaLaActual(t *testing.T) {
	db := setupNoteDocumentTestDB(t)
	svc := &BillingService{db: db}
	now := time.Now()
	db.Create(&database.TenantCompanyConfig{RUC: "20123456789", BusinessName: "EMPRESA SAC", TradeName: "EMPRESA", Address: "Av. Test 123", Ubigeo: "150101", SunatEnabled: true, TaxRate: 18})
	cid := uint(1)
	db.Create(&database.TenantContact{ID: cid, DocType: "RUC", DocNumber: "10193238314", BusinessName: "CLIENTE", Address: "Jr Actual 2", Ubigeo: "150101"})
	db.Create(&database.TenantDocumentSeries{ID: 1, BranchID: 1, Category: "factura", SunatCode: "01", Series: "F002", Active: true})
	db.Create(&database.TenantDocumentSeries{ID: 2, BranchID: 1, Category: "nota_credito", SunatCode: "07", Series: "FC02", Active: true})
	orig := database.TenantSale{BranchID: 1, ContactID: &cid, SeriesID: 1, DocType: "FACTURA", Series: "F002", Correlative: 1, Number: "F002-00000001",
		IssueDate: now, Subtotal: 100, TaxAmount: 18, Total: 118, Currency: "PEN", Status: "paid", BillingStatus: "accepted", OperationTypeCode: "0101"}
	db.Create(&orig)
	line := database.TenantSaleItem{Code: "P", Description: "Prod", Unit: "NIU", Quantity: 1, UnitPrice: 118, TaxRate: 18, IgvAffectationType: "10", Subtotal: 100, TaxAmount: 18, Total: 118}
	line.SaleID = orig.ID
	db.Create(&line)
	oid := orig.ID
	nc := database.TenantSale{BranchID: 1, ContactID: &cid, SeriesID: 2, DocType: "NOTA_CREDITO", Series: "FC02", Correlative: 1, Number: "FC02-00000001",
		IssueDate: now, Subtotal: 100, TaxAmount: 18, Total: 118, Currency: "PEN", Status: "paid", BillingStatus: "pending", OriginalSaleID: &oid, NoteReasonCode: "01", Notes: "x"}
	db.Create(&nc)
	ncLine := line
	ncLine.ID, ncLine.SaleID = 0, nc.ID
	db.Create(&ncLine)

	prev := `{"tipoDoc":"07","client":{"tipoDoc":"6","numDoc":"10193238314","rznSocial":"CLIENTE","address":{"ubigueo":"150101","codigoPais":"PE","direccion":"Jr Enviada 1"}}}`
	db.Create(&database.TenantInvoice{SaleID: nc.ID, NotePayloadJSON: prev, SunatStatus: "error"})

	p, err := svc.buildNotePayload(nc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Client.Address == nil || p.Client.Address.Direccion != "Jr Enviada 1" {
		t.Fatalf("NC en error: dirección %+v (debía ser la enviada antes)", p.Client.Address)
	}

	db.Model(&database.TenantInvoice{}).Where("sale_id = ?", nc.ID).Update("sunat_status", "rejected")
	p, err = svc.buildNotePayload(nc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Client.Address == nil || p.Client.Address.Direccion != "Jr Actual 2" {
		t.Fatalf("NC rechazada: dirección %+v (debía ser la actual)", p.Client.Address)
	}
}
