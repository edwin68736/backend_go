package service

import (
	"fmt"
	"regexp"
	"strings"

	"tukifac/pkg/database"
	"tukifac/pkg/facturador"
)

// Motivos de traslado (catálogo 20) de la guía remitente y los datos propios de cada uno. Un
// código fuera de esta lista se rechaza con un mensaje claro en vez de generar un XML que SUNAT
// rechazaría.
const (
	greMotivoVenta              = "01"
	greMotivoCompra             = "02"
	greMotivoVentaTerceros      = "03"
	greMotivoTrasladoLocal      = "04"
	greMotivoConsignacion       = "05"
	greMotivoDevolucion         = "06"
	greMotivoRecojoTransformado = "07"
	greMotivoImportacion        = "08"
	greMotivoExportacion        = "09"
	greMotivoOtros              = "13"
	greMotivoVentaConfirmacion  = "14"
	greMotivoTransformacion     = "17"
	greMotivoItinerante         = "18"
	greMotivoZonaPrimaria       = "19"

	// greCodLocalPrincipal establecimiento anexo "0000" (domicilio fiscal) del catálogo SUNAT.
	greCodLocalPrincipal = "0000"
	greObservacionMax    = 250
	greDesTrasladoMax    = 100

	greIndM1L                = "SUNAT_Envio_IndicadorTrasladoVehiculoM1L"
	greIndRetornoEnvases     = "SUNAT_Envio_IndicadorRetornoVehiculoEnvaseVacio"
	greIndRetornoVacio       = "SUNAT_Envio_IndicadorRetornoVehiculoVacio"
	greIndTransbordo         = "SUNAT_Envio_IndicadorTransbordoProgramado"
	greIndPagaFleteRemitente = "SUNAT_Envio_IndicadorPagadorFlete_Remitente"
	greIndTrasladoTotalDAM   = "SUNAT_Envio_IndicadorTrasladoTotalDAMoDS"
)

var greMotivosSoportados = map[string]string{
	greMotivoVenta:              "Venta",
	greMotivoCompra:             "Compra",
	greMotivoVentaTerceros:      "Venta con entrega a terceros",
	greMotivoTrasladoLocal:      "Traslado entre establecimientos de la misma empresa",
	greMotivoConsignacion:       "Consignación",
	greMotivoDevolucion:         "Devolución",
	greMotivoRecojoTransformado: "Recojo de bienes transformados",
	greMotivoImportacion:        "Importación",
	greMotivoExportacion:        "Exportación",
	greMotivoOtros:              "Otros",
	greMotivoVentaConfirmacion:  "Venta sujeta a confirmación del comprador",
	greMotivoTransformacion:     "Traslado de bienes para transformación",
	greMotivoItinerante:         "Traslado emisor itinerante CP",
	greMotivoZonaPrimaria:       "Traslado a zona primaria",
}

// despatchMotivo devuelve el código de motivo efectivo (vacío = venta).
func despatchMotivo(env DespatchEnvioInput) string {
	m := strings.TrimSpace(env.CodTraslado)
	if m == "" {
		return greMotivoVenta
	}
	return m
}

// despatchDestinatarioEsEmpresa indica los motivos en que el destinatario ES la empresa emisora:
// en el traslado entre establecimientos (04) la mercadería va a otro local propio, y en la compra
// (02) la empresa recoge lo que le vende el proveedor (que figura como tercero).
func despatchDestinatarioEsEmpresa(sunatCode, motivo string) bool {
	if sunatCode != "09" {
		return false
	}
	switch motivo {
	case greMotivoTrasladoLocal, greMotivoCompra, greMotivoRecojoTransformado, greMotivoImportacion, greMotivoItinerante:
		return true
	}
	return false
}

// despatchPermiteDestinatarioEmpresa motivos en que el destinatario puede ser la propia empresa
// aunque lo elija el usuario (los forzados ya lo son por regla).
func despatchPermiteDestinatarioEmpresa(motivo string) bool {
	return motivo == greMotivoOtros || motivo == greMotivoZonaPrimaria
}

// despatchTerceroEsProveedor motivos en que el tercero (SellerSupplierParty) es el proveedor de
// quien se recoge la mercadería: compra y recojo de bienes transformados.
func despatchTerceroEsProveedor(sunatCode, motivo string) bool {
	return sunatCode == "09" && (motivo == greMotivoCompra || motivo == greMotivoRecojoTransformado)
}

// despatchPartidaEsDeTercero motivos en que el punto de partida no es el local del emisor
// (proveedor, recinto aduanero…), por lo que no se completa con el de la sucursal.
func despatchPartidaEsDeTercero(motivo string) bool {
	switch motivo {
	case greMotivoCompra, greMotivoRecojoTransformado, greMotivoImportacion:
		return true
	}
	return false
}

// despatchRequiereDocAduanero motivos que exigen DAM / DS (y, en zona primaria, también el
// manifiesto de carga) como documento relacionado.
func despatchRequiereDocAduanero(motivo string) bool {
	switch motivo {
	case greMotivoImportacion, greMotivoExportacion, greMotivoZonaPrimaria:
		return true
	}
	return false
}

// normalizeDespatchMotivo valida el motivo y completa la descripción por defecto. Solo aplica a la
// guía remitente: la transportista no tiene motivo propio y conserva "01 Venta" como hasta ahora.
func normalizeDespatchMotivo(input *CreateDespatchInput, sunatCode string) error {
	if sunatCode != "09" {
		if strings.TrimSpace(input.Envio.CodTraslado) == "" {
			input.Envio.CodTraslado = greMotivoVenta
		}
		if strings.TrimSpace(input.Envio.DesTraslado) == "" {
			input.Envio.DesTraslado = greMotivosSoportados[greMotivoVenta]
		}
		return nil
	}
	motivo := despatchMotivo(input.Envio)
	nombre, ok := greMotivosSoportados[motivo]
	if !ok {
		return fmt.Errorf("el motivo de traslado %q no es válido para la guía remitente (catálogo 20 de SUNAT)", motivo)
	}
	input.Envio.CodTraslado = motivo
	des := strings.TrimSpace(input.Envio.DesTraslado)
	if motivo == greMotivoOtros {
		if des == "" || strings.EqualFold(des, nombre) {
			return fmt.Errorf("describa el motivo del traslado (obligatorio cuando el motivo es «Otros»)")
		}
	} else if des == "" {
		des = nombre
	}
	if len([]rune(des)) > greDesTrasladoMax {
		des = string([]rune(des)[:greDesTrasladoMax])
	}
	input.Envio.DesTraslado = des
	return nil
}

// applyDespatchMotivoParties fija las partes que el motivo determina: destinatario = empresa en
// traslado entre locales y compra. Se hace en el servidor para que ningún cliente pueda emitir
// una guía 04 o 02 con un destinatario ajeno.
func applyDespatchMotivoParties(input *CreateDespatchInput, sunatCode, ruc, razon, address, ubigeo string) {
	if !despatchDestinatarioEsEmpresa(sunatCode, despatchMotivo(input.Envio)) {
		return
	}
	input.Destinatario = DespatchDestinatarioInput{
		TipoDoc:   "6",
		NumDoc:    strings.TrimSpace(ruc),
		RznSocial: strings.TrimSpace(razon),
		Address:   strings.TrimSpace(address),
		Ubigeo:    strings.TrimSpace(ubigeo),
	}
	switch despatchMotivo(input.Envio) {
	case greMotivoTrasladoLocal, greMotivoItinerante, greMotivoImportacion:
		input.Tercero = nil
	}
}

func normalizeGreAddress(s string) string {
	return strings.ToUpper(strings.Join(strings.Fields(s), " "))
}

// validateDespatchMotivoRules reglas de negocio por motivo (solo guía remitente).
func validateDespatchMotivoRules(input CreateDespatchInput, sunatCode string) error {
	if sunatCode != "09" {
		return nil
	}
	env := input.Envio
	switch despatchMotivo(env) {
	case greMotivoTrasladoLocal:
		sameUbigeo := strings.TrimSpace(env.PartidaUbigueo) == strings.TrimSpace(env.LlegadaUbigueo)
		sameDir := normalizeGreAddress(env.PartidaDireccion) == normalizeGreAddress(env.LlegadaDireccion)
		if sameUbigeo && sameDir {
			return fmt.Errorf("en un traslado entre locales el destino debe ser distinto del origen: elija otra sucursal de llegada")
		}
	case greMotivoCompra, greMotivoRecojoTransformado:
		t := input.Tercero
		quien := "una compra"
		if despatchMotivo(env) == greMotivoRecojoTransformado {
			quien = "el recojo de bienes transformados"
		}
		if t == nil || strings.TrimSpace(t.NumDoc) == "" || strings.TrimSpace(t.RznSocial) == "" {
			return fmt.Errorf("en %s indique el proveedor (documento y razón social)", quien)
		}
		if strings.TrimSpace(t.NumDoc) == strings.TrimSpace(input.Destinatario.NumDoc) {
			return fmt.Errorf("el proveedor no puede ser la misma empresa emisora")
		}
	case greMotivoTransformacion:
		// SUNAT beta rechazó la guía con 3417 (cbc:ID/schemeID "1") al identificar con DNI a quien transforma.
		if strings.TrimSpace(input.Destinatario.TipoDoc) != "6" {
			return fmt.Errorf("en el traslado para transformación, quien transforma los bienes debe tener RUC (SUNAT no acepta DNI en este motivo)")
		}
	case greMotivoVentaTerceros:
		c := input.Comprador
		if c == nil || strings.TrimSpace(c.NumDoc) == "" || strings.TrimSpace(c.RznSocial) == "" {
			return fmt.Errorf("en una venta con entrega a terceros indique el comprador (documento y razón social)")
		}
		if strings.TrimSpace(c.NumDoc) == strings.TrimSpace(input.Destinatario.NumDoc) {
			return fmt.Errorf("el comprador debe ser distinto del destinatario que recibe la mercadería; si son la misma persona use el motivo «Venta»")
		}
	case greMotivoImportacion, greMotivoExportacion, greMotivoZonaPrimaria:
		if err := validateDespatchPartidaAnexo(env); err != nil {
			return err
		}
		if err := requireCustomsDoc(input.DocsRelacionados, despatchMotivo(env)); err != nil {
			return err
		}
	}
	if env.IndTrasladoTotalDAM && !despatchRequiereDocAduanero(despatchMotivo(env)) {
		return fmt.Errorf("el indicador de traslado total de la DAM/DS solo aplica a importación, exportación y traslado a zona primaria")
	}
	return nil
}

// Tipos de documento relacionado aduaneros (catálogo 61).
const (
	greDocDAM        = "50"
	greDocDS         = "52"
	// Manifiesto de carga: código 91 del catálogo 61 (SUNAT beta rechazó el 80 con 3445).
	greDocManifiesto = "91"
	// Cita/orden de entrega de mercancías del terminal portuario (vigente desde 1-jun-2026).
	greDocCitaPortuaria = "92"
)

var (
	// Correlativo final de la DAM/DS: hasta 6 dígitos y sin ceros a la izquierda (error 3441).
	greDamRe        = regexp.MustCompile(`^\d{3}-\d{4}-\d{2}-[1-9]\d{0,5}$`)
	greManifiestoRe = regexp.MustCompile(`^[0-9A-Z][0-9A-Z-]{4,29}$`)
)

func isCustomsDocType(t string) bool {
	return t == greDocDAM || t == greDocDS || t == greDocManifiesto || t == greDocCitaPortuaria
}

// greRegimenAduanero régimen que debe llevar la DAM/DS según el motivo: 10 = importación para
// consumo, 40 = exportación definitiva. SUNAT beta rechazó (3441) una DS de régimen 10 en una
// exportación; la regla es una deducción de ese rechazo y de las reglas publicadas por los OSE.
var greRegimenAduanero = map[string]string{greMotivoImportacion: "10", greMotivoExportacion: "40"}

func damRegimen(nro string) string {
	parts := strings.Split(strings.TrimSpace(nro), "-")
	if len(parts) != 4 {
		return ""
	}
	return parts[2]
}

// requireCustomsDoc importación y exportación exigen DAM o DS (con el régimen del motivo); zona
// primaria admite además el manifiesto de carga (91) o la cita del terminal portuario (92).
func requireCustomsDoc(docs []DespatchRelatedDocInput, motivo string) error {
	for _, d := range docs {
		nro := strings.TrimSpace(d.Nro)
		if nro == "" {
			continue
		}
		switch strings.TrimSpace(d.Tipo) {
		case greDocDAM, greDocDS:
			if reg, ok := greRegimenAduanero[motivo]; ok && damRegimen(nro) != reg {
				return fmt.Errorf("en %s el régimen de la DAM/DS debe ser %s (formato 118-2026-%s-123456)", strings.ToLower(greMotivosSoportados[motivo]), reg, reg)
			}
			return nil
		case greDocManifiesto, greDocCitaPortuaria:
			if motivo == greMotivoZonaPrimaria {
				return nil
			}
		}
	}
	if motivo == greMotivoZonaPrimaria {
		return fmt.Errorf("en el traslado a zona primaria indique la DAM, la DS, el manifiesto de carga o la cita del terminal portuario como documento relacionado")
	}
	return fmt.Errorf("en %s indique la DAM o la DS como documento relacionado (formato 118-2026-%s-123456)", strings.ToLower(greMotivosSoportados[motivo]), greRegimenAduanero[motivo])
}

func appendUniqueString(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

// despatchExtraIndicators indicadores opcionales (M1/L, retornos, transbordo, flete).
func despatchExtraIndicators(env DespatchEnvioInput, sunatCode string) []string {
	var out []string
	if sunatCode == "09" && env.IndM1L {
		out = append(out, greIndM1L)
	}
	if env.IndRetornoEnvases {
		out = append(out, greIndRetornoEnvases)
	}
	if env.IndRetornoVehiculoVacio {
		out = append(out, greIndRetornoVacio)
	}
	if env.IndTransbordo {
		out = append(out, greIndTransbordo)
	}
	if sunatCode == "31" && env.PagaFleteRemitente {
		out = append(out, greIndPagaFleteRemitente)
	}
	if sunatCode == "09" && env.IndTrasladoTotalDAM && despatchRequiereDocAduanero(despatchMotivo(env)) {
		out = append(out, greIndTrasladoTotalDAM)
	}
	return out
}

// buildDespatchSecondaryDriver conductor secundario (opcional): todo o nada.
func buildDespatchSecondaryDriver(c *DespatchChoferInput) (*facturador.DespatchDriver, error) {
	if c == nil {
		return nil, nil
	}
	doc := strings.TrimSpace(c.Doc)
	lic := normalizeGreLicencia(c.Licencia)
	if doc == "" && lic == "" {
		return nil, nil
	}
	if err := validateDespatchDriverFields(DespatchEnvioInput{ChoferDoc: doc, ChoferLicencia: lic}, true); err != nil {
		return nil, fmt.Errorf("segundo conductor: %w", err)
	}
	tipo := strings.TrimSpace(c.TipoDoc)
	if tipo == "" {
		tipo = "1"
	}
	nombres := strings.TrimSpace(c.Nombres)
	apellidos := strings.TrimSpace(c.Apellidos)
	if nombres == "" && apellidos == "" {
		nombres = "CONDUCTOR"
	}
	return &facturador.DespatchDriver{Tipo: "Secundario", TipoDoc: tipo, NroDoc: doc, Nombres: nombres, Apellidos: apellidos, Licencia: lic}, nil
}

// buildDespatchRelatedDocs documentos relacionados manuales (catálogo 61).
var greRelatedDocNroRe = regexp.MustCompile(`^[A-Z0-9]{4}-\d{1,8}$`)

// validateDespatchRelatedDocs formato (no existencia) de los documentos relacionados: tipo del
// catálogo 61, número SERIE-NÚMERO y, si viene, RUC del emisor de 11 dígitos.
func validateDespatchRelatedDocs(in []DespatchRelatedDocInput) error {
	for _, d := range in {
		nro := strings.ToUpper(strings.TrimSpace(d.Nro))
		if nro == "" {
			continue
		}
		tipo := strings.TrimSpace(d.Tipo)
		switch tipo {
		case "", "01", "03", "09", "31", greDocDAM, greDocDS, greDocManifiesto, greDocCitaPortuaria:
		default:
			return fmt.Errorf("documento relacionado %s: tipo %q no admitido", nro, d.Tipo)
		}
		if tipo == greDocDAM || tipo == greDocDS {
			if !greDamRe.MatchString(nro) {
				return fmt.Errorf("documento relacionado %s: use el formato DAM/DS 118-2026-10-123456 (aduana-año-régimen-correlativo de hasta 6 dígitos, sin ceros a la izquierda)", nro)
			}
			continue
		}
		if tipo == greDocCitaPortuaria {
			if e := strings.TrimSpace(d.Emisor); !greRucRe.MatchString(e) {
				return fmt.Errorf("documento relacionado %s: indique el RUC (11 dígitos) del administrador portuario que emitió la cita", nro)
			}
		}
		if tipo == greDocManifiesto || tipo == greDocCitaPortuaria {
			if !greManifiestoRe.MatchString(nro) {
				return fmt.Errorf("documento relacionado %s: número de manifiesto o cita portuaria no válido", nro)
			}
			continue
		}
		if !greRelatedDocNroRe.MatchString(nro) {
			return fmt.Errorf("documento relacionado %s: use el formato SERIE-NÚMERO (serie de 4 caracteres, por ejemplo T001-123)", nro)
		}
		if e := strings.TrimSpace(d.Emisor); e != "" && !greRucRe.MatchString(e) {
			return fmt.Errorf("documento relacionado %s: el RUC del emisor debe tener 11 dígitos", nro)
		}
	}
	return nil
}

var greRucRe = regexp.MustCompile(`^\d{11}$`)

// buildDespatchRelatedDocs documentos relacionados manuales (catálogo 61), sin repetidos. El
// emisor explícito del formulario se respeta tal cual.
func buildDespatchRelatedDocs(in []DespatchRelatedDocInput) ([]facturador.DespatchAdditionalDoc, error) {
	if err := validateDespatchRelatedDocs(in); err != nil {
		return nil, err
	}
	var out []facturador.DespatchAdditionalDoc
	seen := map[string]bool{}
	for _, d := range in {
		nro := strings.ToUpper(strings.TrimSpace(d.Nro))
		if nro == "" {
			continue
		}
		tipo := strings.TrimSpace(d.Tipo)
		if tipo == "" {
			tipo = "09"
		}
		emisor := strings.TrimSpace(d.Emisor)
		if isCustomsDocType(tipo) && tipo != greDocCitaPortuaria {
			emisor = "" // DAM/DS/MC los emite la aduana: no llevan RUC emisor (la cita 92 sí: administrador portuario)
		}
		key := tipo + "|" + emisor + "|" + nro
		if seen[key] {
			continue
		}
		seen[key] = true
		desc := "Documento relacionado"
		switch tipo {
		case "01":
			desc = "Factura"
		case "03":
			desc = "Boleta de Venta"
		case "09":
			desc = "Guía de Remisión Remitente"
		case "31":
			desc = "Guía de Remisión Transportista"
		case greDocDAM:
			desc = "Declaración Aduanera de Mercancías"
		case greDocDS:
			desc = "Declaración Simplificada"
		case greDocManifiesto:
			desc = "Manifiesto de Carga"
		case greDocCitaPortuaria:
			desc = "Cita/Orden de Entrega de Mercancías del Terminal Portuario"
		}
		out = append(out, facturador.DespatchAdditionalDoc{Tipo: tipo, Nro: nro, TipoDesc: desc, Emisor: emisor})
	}
	return out, nil
}

// applyDespatchBranchDefaults usa el punto de partida de la sucursal de la guía (dirección y
// domicilio fiscal de la sucursal, con la empresa como último recurso) cuando el formulario no
// lo envió. En la compra el punto de partida es el del proveedor, por eso no se completa.
func (s *BillingService) applyDespatchBranchDefaults(input *CreateDespatchInput, sunatCode string, company *database.TenantCompanyConfig) {
	if sunatCode != "09" || despatchPartidaEsDeTercero(despatchMotivo(input.Envio)) {
		return
	}
	env := &input.Envio
	if strings.TrimSpace(env.PartidaDireccion) != "" && strings.TrimSpace(env.PartidaUbigueo) != "" {
		return
	}
	var branch database.TenantBranch
	if input.BranchID == 0 || s.db.Select("id", "address", "fiscal_domicile_code").First(&branch, input.BranchID).Error != nil {
		branch = database.TenantBranch{}
	}
	if strings.TrimSpace(env.PartidaDireccion) == "" {
		env.PartidaDireccion = firstNonEmptyTrim(branch.Address, company.Address)
	}
	if strings.TrimSpace(env.PartidaUbigueo) == "" {
		code := strings.TrimSpace(branch.FiscalDomicileCode)
		if len(code) != 6 {
			code = strings.TrimSpace(company.Ubigeo)
		}
		env.PartidaUbigueo = code
	}
}

func firstNonEmptyTrim(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

// fillRelatedGreIssuer en la guía transportista, la GRE remitente relacionada la emitió el
// remitente: SUNAT (3380) exige su RUC como emisor del documento relacionado.
func fillRelatedGreIssuer(docs []facturador.DespatchAdditionalDoc, sunatCode string, remitente DespatchDestinatarioInput) {
	if sunatCode != "31" {
		return
	}
	_, num := normalizeGrePartyDoc(remitente.TipoDoc, remitente.NumDoc)
	if len(num) != 11 {
		return
	}
	for i := range docs {
		if docs[i].Tipo == "09" && docs[i].Emisor == "" {
			docs[i].Emisor = num
		}
	}
}

// assignDespatchExtraParties completa el tercero (proveedor en compra / recojo de bienes
// transformados) y el comprador (venta con entrega a terceros) del payload de la guía remitente.
func assignDespatchExtraParties(payload *facturador.DespatchPayload, input CreateDespatchInput, sunatCode string) {
	if sunatCode != "09" {
		return
	}
	if input.Tercero != nil && strings.TrimSpace(input.Tercero.NumDoc) != "" {
		tTipo, tNum := normalizeGrePartyDoc(input.Tercero.TipoDoc, input.Tercero.NumDoc)
		payload.Tercero = &facturador.InvoiceClient{TipoDoc: tTipo, NumDoc: tNum, RznSocial: strings.TrimSpace(input.Tercero.RznSocial)}
	}
	if despatchMotivo(input.Envio) == greMotivoVentaTerceros && input.Comprador != nil && strings.TrimSpace(input.Comprador.NumDoc) != "" {
		cTipo, cNum := normalizeGrePartyDoc(input.Comprador.TipoDoc, input.Comprador.NumDoc)
		payload.Comprador = &facturador.InvoiceClient{TipoDoc: cTipo, NumDoc: cNum, RznSocial: strings.TrimSpace(input.Comprador.RznSocial)}
	}
}

// validateDespatchPartidaAnexo RUC y código de establecimiento anexo del punto de partida
// (importación: depósito temporal de la DAM). SUNAT beta rechazó con 3365 una importación sin ellos.
func validateDespatchPartidaAnexo(env DespatchEnvioInput) error {
	if err := validateAnexo(env.LlegadaRuc, env.LlegadaCodLocal, "llegada"); err != nil {
		return err
	}
	return validateAnexo(env.PartidaRuc, env.PartidaCodLocal, "partida")
}

func validateAnexo(rucIn, codIn, lado string) error {
	ruc := strings.TrimSpace(rucIn)
	cod := strings.TrimSpace(codIn)
	if ruc == "" && cod == "" {
		return nil
	}
	if !greRucRe.MatchString(ruc) {
		return fmt.Errorf("el RUC del establecimiento de %s debe tener 11 dígitos", lado)
	}
	if cod != "" && !regexp.MustCompile(`^\d{4}$`).MatchString(cod) {
		return fmt.Errorf("el código de establecimiento anexo debe tener 4 dígitos (0000 si es el principal)")
	}
	return nil
}

// applyDespatchPartidaAnexo completa RUC y código anexo del punto de partida en la importación.
func applyDespatchPartidaAnexo(partida *facturador.DespatchDirection, env DespatchEnvioInput, sunatCode string) {
	if sunatCode == "09" && despatchMotivo(env) == greMotivoImportacion && strings.TrimSpace(env.PartidaRuc) != "" {
		partida.Ruc = strings.TrimSpace(env.PartidaRuc)
		partida.CodLocal = firstNonEmptyTrim(env.PartidaCodLocal, greCodLocalPrincipal)
	}
}

// despatchUnidadParaMotivo en importación, exportación y mercancía extranjera SUNAT usa el
// catálogo 65 de unidades: «NIU» no existe ahí (beta rechazó con 3446) y la unidad genérica es «U».
func despatchUnidadParaMotivo(unidad, motivo, sunatCode string) string {
	if sunatCode == "09" && despatchRequiereDocAduanero(motivo) {
		if u := strings.ToUpper(strings.TrimSpace(unidad)); u == "NIU" || u == "ZZ" || u == "" {
			return "U"
		}
	}
	return unidad
}

// applyDespatchLlegadaAnexo RUC y código anexo del punto de llegada en la exportación (SUNAT 3369).
func applyDespatchLlegadaAnexo(llegada *facturador.DespatchDirection, env DespatchEnvioInput, sunatCode string) {
	if sunatCode == "09" && despatchMotivo(env) == greMotivoExportacion && strings.TrimSpace(env.LlegadaRuc) != "" {
		llegada.Ruc = strings.TrimSpace(env.LlegadaRuc)
		llegada.CodLocal = firstNonEmptyTrim(env.LlegadaCodLocal, greCodLocalPrincipal)
	}
}
