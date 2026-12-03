package service

import (
	"encoding/json"
	"testing"
	"time"

	rsvc "tukifac/internal/restaurant/service"
	salesvc "tukifac/internal/sales/service"
	"tukifac/pkg/database"
	"tukifac/pkg/tax"
)

// quickWithAddress: venta rápida del POS (Checkout → BillTable) eligiendo la dirección del cliente.
func (f *recipeFlow) quickWithAddress(addressID *uint) (*database.TenantSale, error) {
	contact := f.contact
	return rsvc.NewRestaurantPOSCheckoutService(f.db).Checkout(rsvc.POSCheckoutInput{
		BranchID: 1, UserID: 1, OrderType: rsvc.OrderTypeQuickSale, Items: []rsvc.NewOrderItem{item(f.burger, 1)},
		SeriesID: f.boletaSeries, DocType: "BOLETA", ContactID: &contact, ContactAddressID: addressID,
		Payments: cashPay(), IssueDate: time.Now(),
	}, tax.LoadFromDB(f.db))
}

// Regla F3 (flujo real: POS → venta → emisión): el cliente tiene dos direcciones; la elegida al vender —no la principal— es la que
// recibe el facturador y la que queda en payload_json; editar o borrar esa dirección (o cambiar la principal) después no altera
// el reenvío; una API vieja (sin contact_address_id) sigue tomando la principal; un id ajeno se rechaza.
func TestSaleClientAddress_ElegidaSeCongelaEnLaVentaYEnElComprobante(t *testing.T) {
	f := newRecipeFlow(t)
	var cfg database.TenantCompanyConfig
	must(t, f.db.First(&cfg).Error)
	c := database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "20100070970", BusinessName: "CLIENTE SAC", Active: true}
	must(t, f.db.Create(&c).Error)
	must(t, database.SetContactPrimaryAddress(f.db, c.ID, "Av. Principal 1", "150101", ""))
	second := database.TenantContactAddress{ContactID: c.ID, Label: "Almacén", Address: "Jr. Almacén 2", Ubigeo: "150101"}
	must(t, f.db.Create(&second).Error)
	f.contact = c.ID

	// Id de otro cliente: se rechaza y no se crea venta.
	other := database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "20131312955", BusinessName: "OTRO", Active: true}
	must(t, f.db.Create(&other).Error)
	must(t, database.SetContactPrimaryAddress(f.db, other.ID, "Jr. Ajena 9", "150101", ""))
	var foreign database.TenantContactAddress
	must(t, f.db.Where("contact_id = ?", other.ID).First(&foreign).Error)
	if _, err := f.quickWithAddress(&foreign.ID); err == nil {
		t.Fatal("una dirección de otro cliente debía rechazarse")
	}

	// Venta con la dirección SECUNDARIA elegida.
	sale, err := f.quickWithAddress(&second.ID)
	must(t, err)
	row := database.LoadSaleClientAddress(f.db, sale.ID, c.ID)
	if row == nil || row.Address != "Jr. Almacén 2" || row.ContactAddressID == nil || *row.ContactAddressID != second.ID {
		t.Fatalf("dirección congelada de la venta: %+v", row)
	}
	n := len(f.sent)
	_, err = f.billing.emitInvoiceDocument(sale.ID, &cfg)
	must(t, err)
	if got := addrLine(clientOf(t, f.sent[n])); got != "Jr. Almacén 2|150101" {
		t.Fatalf("documento enviado: dirección %q (debía ser la elegida)", got)
	}
	var inv database.TenantInvoice
	must(t, f.db.Where("sale_id = ?", sale.ID).First(&inv).Error)
	var stored struct{ Client map[string]any }
	must(t, json.Unmarshal([]byte(inv.PayloadJSON), &stored))
	if got := addrLine(stored.Client); got != "Jr. Almacén 2|150101" {
		t.Fatalf("payload_json guardado: dirección %q", got)
	}

	// Venta 2 con la elegida, pero ANTES de emitir se edita y luego se borra la dirección: el primer armado usa la copia congelada.
	sale2, err := f.quickWithAddress(&second.ID)
	must(t, err)
	must(t, f.db.Model(&database.TenantContactAddress{}).Where("id = ?", second.ID).Update("address", "Jr. Cambiada 77").Error)
	must(t, f.db.Delete(&database.TenantContactAddress{}, second.ID).Error)
	m := len(f.sent)
	_, err = f.billing.emitInvoiceDocument(sale2.ID, &cfg)
	must(t, err)
	if got := addrLine(clientOf(t, f.sent[m])); got != "Jr. Almacén 2|150101" {
		t.Fatalf("emisión tras editar/borrar la dirección: %q (debía ser la congelada)", got)
	}

	// Venta 3 sin contact_address_id (API/app vieja): toma la principal vigente.
	sale3, err := f.quickWithAddress(nil)
	must(t, err)
	k := len(f.sent)
	_, err = f.billing.emitInvoiceDocument(sale3.ID, &cfg)
	must(t, err)
	if got := addrLine(clientOf(t, f.sent[k])); got != "Av. Principal 1|150101" {
		t.Fatalf("sin dirección elegida: %q (debía ser la principal)", got)
	}
}

// Comprobante rechazado: se corrige a propósito con los datos vigentes de la dirección elegida; si esa dirección se borró, vale la
// copia congelada. Y la dirección del PDF sale de la venta, no del contacto.
func TestSaleClientAddress_RechazoTomaVigenteYBorradaConservaCopia(t *testing.T) {
	f := newRecipeFlow(t)
	var cfg database.TenantCompanyConfig
	must(t, f.db.First(&cfg).Error)
	c := database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "20100070970", BusinessName: "CLIENTE SAC", Active: true}
	must(t, f.db.Create(&c).Error)
	must(t, database.SetContactPrimaryAddress(f.db, c.ID, "Av. Principal 1", "150101", ""))
	second := database.TenantContactAddress{ContactID: c.ID, Label: "Almacén", Address: "Jr. Almacén 2", Ubigeo: "150101"}
	must(t, f.db.Create(&second).Error)
	f.contact = c.ID
	sale, err := f.quickWithAddress(&second.ID)
	must(t, err)
	n := len(f.sent)
	_, err = f.billing.emitInvoiceDocument(sale.ID, &cfg)
	must(t, err)

	must(t, f.db.Model(&database.TenantInvoice{}).Where("sale_id = ?", sale.ID).Update("sunat_status", "rejected").Error)
	must(t, f.db.Model(&database.TenantContactAddress{}).Where("id = ?", second.ID).Update("address", "Jr. Corregida 3").Error)
	_, err = f.billing.emitInvoiceDocument(sale.ID, &cfg)
	must(t, err)
	if got := addrLine(clientOf(t, f.sent[n+1])); got != "Jr. Corregida 3|150101" {
		t.Fatalf("tras rechazo: %q (debía ser la vigente de la dirección elegida)", got)
	}

	must(t, f.db.Delete(&database.TenantContactAddress{}, second.ID).Error)
	_, err = f.billing.emitInvoiceDocument(sale.ID, &cfg)
	must(t, err)
	if got := addrLine(clientOf(t, f.sent[n+2])); got != "Jr. Almacén 2|150101" {
		t.Fatalf("rechazo con dirección borrada: %q (debía ser la copia congelada)", got)
	}
}

// Nota de venta → comprobante: la factura/boleta lleva la dirección que se eligió al vender la nota aunque después se haya
// editado o borrado; con otro cliente usa la principal de ese cliente; y se puede elegir otra al convertir.
func TestSaleClientAddress_ConversionDeNotaDeVentaHeredaLaElegida(t *testing.T) {
	f := newRecipeFlow(t)
	var cfg database.TenantCompanyConfig
	must(t, f.db.First(&cfg).Error)
	c := database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "20100070970", BusinessName: "CLIENTE SAC", Active: true}
	must(t, f.db.Create(&c).Error)
	must(t, database.SetContactPrimaryAddress(f.db, c.ID, "Av. Principal 1", "150101", ""))
	second := database.TenantContactAddress{ContactID: c.ID, Label: "Almacén", Address: "Jr. Almacén 2", Ubigeo: "150101"}
	must(t, f.db.Create(&second).Error)
	third := database.TenantContactAddress{ContactID: c.ID, Label: "Oficina", Address: "Av. Oficina 3", Ubigeo: "150101"}
	must(t, f.db.Create(&third).Error)
	f.contact = c.ID
	contact := c.ID
	mkNV := func(addr *uint) *database.TenantSale {
		nv, err := rsvc.NewRestaurantPOSCheckoutService(f.db).Checkout(rsvc.POSCheckoutInput{
			BranchID: 1, UserID: 1, OrderType: rsvc.OrderTypeQuickSale, Items: []rsvc.NewOrderItem{item(f.burger, 1)},
			SeriesID: f.nvSeries, DocType: "NOTA_VENTA", ContactID: &contact, ContactAddressID: addr,
			Payments: cashPay(), IssueDate: time.Now(),
		}, tax.LoadFromDB(f.db))
		must(t, err)
		return nv
	}
	convert := func(nv *database.TenantSale, addr *uint) *database.TenantSale {
		b, err := salesvc.NewSaleService(f.db).IssueElectronicFromNotaWithAddress(nv.ID, f.boletaSeries, 1, "", 0, nil, addr)
		must(t, err)
		return b
	}
	emitted := func(b *database.TenantSale) string {
		n := len(f.sent)
		_, err := f.billing.emitInvoiceDocument(b.ID, &cfg)
		must(t, err)
		return addrLine(clientOf(t, f.sent[n]))
	}

	// 1) Hereda la de la nota, aunque se edite la dirección entre la nota y la conversión.
	nv := mkNV(&second.ID)
	must(t, f.db.Model(&database.TenantContactAddress{}).Where("id = ?", second.ID).Update("address", "Jr. Editada 9").Error)
	if got := emitted(convert(nv, nil)); got != "Jr. Almacén 2|150101" {
		t.Fatalf("conversión heredando: %q (debía ser la de la nota)", got)
	}
	// 2) Al convertir se elige OTRA: manda la elegida.
	nv2 := mkNV(&second.ID)
	if got := emitted(convert(nv2, &third.ID)); got != "Av. Oficina 3|150101" {
		t.Fatalf("conversión con otra elegida: %q", got)
	}
	// 3) Dirección ajena al convertir: error y la nota sigue sin convertirse.
	nv3 := mkNV(nil)
	foreign := database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "20131312955", BusinessName: "OTRO", Active: true}
	must(t, f.db.Create(&foreign).Error)
	must(t, database.SetContactPrimaryAddress(f.db, foreign.ID, "Jr. Ajena 9", "150101", ""))
	var fa database.TenantContactAddress
	must(t, f.db.Where("contact_id = ?", foreign.ID).First(&fa).Error)
	if _, err := salesvc.NewSaleService(f.db).IssueElectronicFromNotaWithAddress(nv3.ID, f.boletaSeries, 1, "", 0, nil, &fa.ID); err == nil {
		t.Fatal("una dirección de otro cliente debía rechazarse al convertir")
	}
}

// Regla F4: la NC/ND lleva la dirección que tenía la venta original al venderla (la elegida), aunque después se edite o borre;
// se verifica en el note_payload_json guardado, creado por el flujo real (CreateCreditNote / CreateDebitNoteForSale).
func TestSaleClientAddress_NotaDeCreditoYDebitoHeredanLaDeLaVentaOriginal(t *testing.T) {
	f := newRecipeFlow(t)
	c := database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "20100070970", BusinessName: "CLIENTE SAC", Active: true}
	must(t, f.db.Create(&c).Error)
	must(t, database.SetContactPrimaryAddress(f.db, c.ID, "Av. Principal 1", "150101", ""))
	second := database.TenantContactAddress{ContactID: c.ID, Label: "Almacén", Address: "Jr. Almacén 2", Ubigeo: "150101"}
	must(t, f.db.Create(&second).Error)
	f.contact = c.ID
	sale, err := f.quickWithAddress(&second.ID)
	must(t, err)
	must(t, f.db.Model(&database.TenantSale{}).Where("id = ?", sale.ID).Update("billing_status", "accepted").Error)
	must(t, f.db.Create(&database.TenantDocumentSeries{BranchID: 1, SunatCode: "08", Series: "BD01", Category: "nota_debito",
		DocType: "NOTA_DEBITO", Active: true, Correlative: 1}).Error)

	// La dirección elegida se edita y luego se borra ANTES de crear las notas.
	must(t, f.db.Model(&database.TenantContactAddress{}).Where("id = ?", second.ID).Update("address", "Jr. Cambiada 77").Error)
	must(t, f.db.Delete(&database.TenantContactAddress{}, second.ID).Error)

	noteAddr := func(raw string) string {
		var st struct{ Client map[string]any }
		must(t, json.Unmarshal([]byte(raw), &st))
		return addrLine(st.Client)
	}
	nc, inv, err := f.billing.CreateCreditNote(sale.ID, "Devolución", "01", nil, 0, "")
	if nc == nil || inv == nil {
		t.Fatalf("no se creó la nota de crédito: %v", err)
	}
	if got := noteAddr(inv.NotePayloadJSON); got != "Jr. Almacén 2|150101" {
		t.Fatalf("NC: dirección %q (debía ser la de la venta original)", got)
	}
	if row := database.LoadSaleClientAddress(f.db, nc.ID, c.ID); row == nil || row.Address != "Jr. Almacén 2" {
		t.Fatalf("la NC debía guardar su copia congelada: %+v", row)
	}
	nd, ndInv, err := f.billing.CreateDebitNoteForSale(sale.ID, "Intereses", "01")
	if nd == nil || ndInv == nil {
		t.Fatalf("no se creó la nota de débito: %v", err)
	}
	if got := noteAddr(ndInv.NotePayloadJSON); got != "Jr. Almacén 2|150101" {
		t.Fatalf("ND: dirección %q (debía ser la de la venta original)", got)
	}
}

// Guía de remisión desde una venta: el destinatario y el punto de llegada se prellenan con la dirección ELEGIDA al vender (no la
// principal ni la actual del contacto); y guardar el destinatario de una guía no pisa la dirección que el contacto ya tiene.
func TestSaleClientAddress_GuiaDesdeVentaUsaLaDireccionElegida(t *testing.T) {
	f := newRecipeFlow(t)
	c := database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "20100070970", BusinessName: "CLIENTE SAC", Active: true}
	must(t, f.db.Create(&c).Error)
	must(t, database.SetContactPrimaryAddress(f.db, c.ID, "Av. Principal 1", "150101", ""))
	second := database.TenantContactAddress{ContactID: c.ID, Label: "Almacén", Address: "Jr. Almacén 2", Ubigeo: "150101"}
	must(t, f.db.Create(&second).Error)
	f.contact = c.ID
	sale, err := f.quickWithAddress(&second.ID)
	must(t, err)
	must(t, f.db.Model(&database.TenantContactAddress{}).Where("id = ?", second.ID).Update("address", "Jr. Cambiada 77").Error)

	var in CreateDespatchInput
	must(t, f.billing.applyDespatchPrefillFromSale(&in, sale.ID))
	if in.Destinatario.Address != "Jr. Almacén 2" || in.Destinatario.Ubigeo != "150101" || in.Envio.LlegadaDireccion != "Jr. Almacén 2" {
		t.Fatalf("guía: destinatario %q/%q, llegada %q (debía ser la elegida al vender)", in.Destinatario.Address, in.Destinatario.Ubigeo, in.Envio.LlegadaDireccion)
	}

	// El destinatario escrito en la guía no pisa la dirección ya registrada del contacto.
	_, err = f.billing.resolveOrCreateDespatchContact(DespatchDestinatarioInput{TipoDoc: "6", NumDoc: c.DocNumber, RznSocial: "CLIENTE SAC",
		Address: "Otra calle 5", Ubigeo: "150102"}, "customer", "20123456789")
	must(t, err)
	var after database.TenantContact
	must(t, f.db.First(&after, c.ID).Error)
	if after.Address != "Av. Principal 1" || after.Ubigeo != "150101" {
		t.Fatalf("la guía pisó la dirección del contacto: %q/%q", after.Address, after.Ubigeo)
	}
}

// La guía no escribe en el contacto aunque este no tenga dirección: con varias direcciones por cliente, el punto de llegada de
// un traslado puntual no debe volverse «la» dirección. Lo escrito en la guía queda congelado en la venta-guía.
func TestGuia_NoEscribeEnElContactoYCongelaSuDireccion(t *testing.T) {
	f := newRecipeFlow(t)
	c := database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "20100070970", BusinessName: "CLIENTE SIN DIRECCION", Active: true}
	must(t, f.db.Create(&c).Error)
	f.contact = c.ID
	id, err := f.billing.resolveOrCreateDespatchContact(DespatchDestinatarioInput{TipoDoc: "6", NumDoc: c.DocNumber, RznSocial: "X",
		Address: "Calle del traslado 9", Ubigeo: "150102"}, "customer", "20123456789")
	must(t, err)
	if id == nil || *id != c.ID {
		t.Fatalf("debía resolver al contacto existente, got %v", id)
	}
	var after database.TenantContact
	must(t, f.db.First(&after, c.ID).Error)
	if after.Address != "" || after.Ubigeo != "" {
		t.Fatalf("la guía llenó la dirección del contacto: %q/%q", after.Address, after.Ubigeo)
	}

	sale, err := f.quickWithAddress(nil)
	must(t, err)
	must(t, database.SaveSaleClientAddressText(f.db, sale.ID+1000, c.ID, " Calle del traslado 9 ", "150102"))
	got := database.LoadSaleClientAddress(f.db, sale.ID+1000, c.ID)
	if got == nil || got.Address != "Calle del traslado 9" || got.Ubigeo != "150102" {
		t.Fatalf("dirección congelada de la guía mal guardada: %+v", got)
	}
}

// Nota independiente (sin venta de Tukifac): lleva la dirección elegida del cliente, congelada en la nota; una dirección que no es
// del cliente se rechaza ANTES de crear la nota.
func TestSaleClientAddress_NotaIndependienteUsaLaDireccionElegida(t *testing.T) {
	f := newRecipeFlow(t)
	c := database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "20100070970", BusinessName: "CLIENTE SAC", Active: true}
	must(t, f.db.Create(&c).Error)
	must(t, database.SetContactPrimaryAddress(f.db, c.ID, "Av. Principal 1", "150101", ""))
	second := database.TenantContactAddress{ContactID: c.ID, Label: "Almacén", Address: "Jr. Almacén 2", Ubigeo: "150101"}
	must(t, f.db.Create(&second).Error)
	other := database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "20100070971", BusinessName: "OTRO", Active: true}
	must(t, f.db.Create(&other).Error)
	foreign := database.TenantContactAddress{ContactID: other.ID, Label: "x", Address: "Ajena 9", Ubigeo: "150101"}
	must(t, f.db.Create(&foreign).Error)

	must(t, f.db.Create(&database.TenantDocumentSeries{BranchID: 1, SunatCode: "07", Series: "FC01", Category: "nota_credito",
		DocType: "NOTA_CREDITO", Active: true, Correlative: 1}).Error)

	in := IndependentNoteInput{BranchID: 1, DocType: "07", ReasonCode: "01", Reason: "Anulación", AffectedDocType: "01",
		AffectedSeries: "F001", AffectedNumber: "12", ContactID: c.ID, Currency: "PEN",
		Items: []IndependentNoteItemInput{{Code: "S001", Description: "Servicio", Unit: "ZZ", Quantity: 1, UnitPrice: 118, IgvAffectationType: "10"}}}

	var before int64
	f.db.Model(&database.TenantSale{}).Count(&before)
	bad := in
	bad.ContactAddressID = &foreign.ID
	if _, _, err := f.billing.CreateIndependentNote(bad); err == nil {
		t.Fatal("una dirección de otro cliente debía rechazarse")
	}
	var after int64
	f.db.Model(&database.TenantSale{}).Count(&after)
	if after != before {
		t.Fatalf("la nota rechazada dejó %d venta(s) a medias", after-before)
	}

	good := in
	good.ContactAddressID = &second.ID
	note, inv, err := f.billing.CreateIndependentNote(good)
	if note == nil || inv == nil {
		t.Fatalf("no se creó la nota independiente: %v", err)
	}
	if row := database.LoadSaleClientAddress(f.db, note.ID, c.ID); row == nil || row.Address != "Jr. Almacén 2" {
		t.Fatalf("la nota debía congelar la dirección elegida: %+v", row)
	}
	var st struct{ Client map[string]any }
	must(t, json.Unmarshal([]byte(inv.NotePayloadJSON), &st))
	if got := addrLine(st.Client); got != "Jr. Almacén 2|150101" {
		t.Fatalf("payload de la nota: dirección %q (debía ser la elegida)", got)
	}
}
