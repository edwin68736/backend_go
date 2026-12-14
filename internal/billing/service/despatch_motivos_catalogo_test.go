package service

import (
	"encoding/json"
	"strings"
	"testing"

	"tukifac/pkg/facturador"
)

// Pruebas del payload final de la guía remitente por cada motivo del catálogo 20. Reproducen el
// orden de CreateDespatch (normalizar → partes forzadas → validar → armar → serializar y
// enriquecer) sin base de datos, y comprueban lo que viaja al facturador.

const testEmisorRazon = "Emisor SAC"

func baseMotivo(cod string) CreateDespatchInput {
	return CreateDespatchInput{
		BranchID: 1, SeriesID: 1,
		Destinatario: DespatchDestinatarioInput{TipoDoc: "6", NumDoc: "20555555555", RznSocial: "Cliente SAC"},
		Envio: DespatchEnvioInput{
			CodTraslado: cod, ModTraslado: greModTrasladoPublico,
			TransportistaRUC: "20123456789", TransportistaRazon: "Transportes SAC",
			FecTraslado: "2026-12-20", PesoTotal: 5, NumBultos: 1,
			PartidaUbigueo: "150101", PartidaDireccion: "Av. Principal 100",
			LlegadaUbigueo: "040101", LlegadaDireccion: "Calle Destino 200",
		},
		Details: []DespatchDetailInput{{Descripcion: "Caja", Cantidad: 2}},
	}
}

// emitirPayload devuelve el payload final (JSON ya enriquecido) o el error de validación.
func emitirPayload(t *testing.T, in CreateDespatchInput) (map[string]interface{}, error) {
	t.Helper()
	if err := normalizeDespatchMotivo(&in, "09"); err != nil {
		return nil, err
	}
	applyDespatchMotivoParties(&in, "09", testEmisorRUC, testEmisorRazon, "Av. Empresa 1", "150101")
	if err := validateDespatchInput(in, "09"); err != nil {
		return nil, err
	}
	if err := validateDespatchBusinessRules(in, "09", testEmisorRUC); err != nil {
		return nil, err
	}
	partida := facturador.DespatchDirection{Ubigueo: in.Envio.PartidaUbigueo, CodigoPais: "PE", Direccion: in.Envio.PartidaDireccion}
	llegada := facturador.DespatchDirection{Ubigueo: in.Envio.LlegadaUbigueo, CodigoPais: "PE", Direccion: in.Envio.LlegadaDireccion}
	if despatchMotivo(in.Envio) == greMotivoTrasladoLocal {
		partida.Ruc, partida.CodLocal = testEmisorRUC, greCodLocalPrincipal
		llegada.Ruc, llegada.CodLocal = testEmisorRUC, greCodLocalPrincipal
	}
	applyDespatchPartidaAnexo(&partida, in.Envio, "09")
	applyDespatchLlegadaAnexo(&llegada, in.Envio, "09")
	shipment := buildDespatchShipment(in, "09", "2026-12-20T10:00:00-05:00", testEmisorRUC, testEmisorRazon, partida, llegada)
	payload := &facturador.DespatchPayload{
		Version: "2022", TipoDoc: "09", Serie: "T001", Correlativo: "1",
		Destinatario: facturador.InvoiceClient{TipoDoc: in.Destinatario.TipoDoc, NumDoc: in.Destinatario.NumDoc, RznSocial: in.Destinatario.RznSocial},
		Envio:        shipment,
	}
	assignDespatchExtraParties(payload, in, "09")
	docs, err := buildDespatchRelatedDocs(in.DocsRelacionados)
	if err != nil {
		return nil, err
	}
	payload.AddDocs = docs
	raw, _ := json.Marshal(payload)
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(enrichDespatchFiscalPayloadJSON(string(raw), "09", "guia_remision")), &m); err != nil {
		t.Fatalf("payload no es JSON: %v", err)
	}
	return m, nil
}

func mustPayload(t *testing.T, in CreateDespatchInput) map[string]interface{} {
	t.Helper()
	m, err := emitirPayload(t, in)
	if err != nil {
		t.Fatalf("la guía debía ser válida: %v", err)
	}
	return m
}

func envioOf(m map[string]interface{}) map[string]interface{} { return m["envio"].(map[string]interface{}) }
func partyOf(m map[string]interface{}, key string) map[string]interface{} {
	p, _ := m[key].(map[string]interface{})
	return p
}
func hasIndicador(m map[string]interface{}, ind string) bool {
	list, _ := envioOf(m)["indicadores"].([]interface{})
	for _, x := range list {
		if x == ind {
			return true
		}
	}
	return false
}
func addDocsOf(m map[string]interface{}) []map[string]interface{} {
	var out []map[string]interface{}
	list, _ := m["addDocs"].([]interface{})
	for _, x := range list {
		out = append(out, x.(map[string]interface{}))
	}
	return out
}

func conDocAduanero(in CreateDespatchInput, tipo, nro string) CreateDespatchInput {
	in.DocsRelacionados = []DespatchRelatedDocInput{{Tipo: tipo, Nro: nro}}
	return in
}

func conDocConEmisor(in CreateDespatchInput, tipo, nro, emisor string) CreateDespatchInput {
	in.DocsRelacionados = []DespatchRelatedDocInput{{Tipo: tipo, Nro: nro, Emisor: emisor}}
	return in
}

func TestCatalogo20_MotivosGenericos_PayloadTrasladaCodigoYDestinatario(t *testing.T) {
	for _, cod := range []string{greMotivoVenta, greMotivoConsignacion, greMotivoDevolucion, greMotivoVentaConfirmacion, greMotivoTransformacion} {
		m := mustPayload(t, baseMotivo(cod))
		env := envioOf(m)
		if env["codTraslado"] != cod {
			t.Errorf("%s: codTraslado = %v", cod, env["codTraslado"])
		}
		if env["desTraslado"] != greMotivosSoportados[cod] {
			t.Errorf("%s: desTraslado = %v", cod, env["desTraslado"])
		}
		if d := partyOf(m, "destinatario"); d["numDoc"] != "20555555555" {
			t.Errorf("%s: destinatario = %v", cod, d)
		}
		if m["tercero"] != nil || m["comprador"] != nil {
			t.Errorf("%s: no debe llevar tercero ni comprador", cod)
		}
		if _, ok := partyOf(m, "destinatario")["address"]; ok && false {
			t.Fatal("unreachable")
		}
	}
}

func TestCatalogo20_MotivosGenericos_NoAdmitenLaPropiaEmpresa(t *testing.T) {
	for _, cod := range []string{greMotivoVenta, greMotivoVentaTerceros, greMotivoConsignacion, greMotivoDevolucion, greMotivoVentaConfirmacion, greMotivoTransformacion, greMotivoExportacion} {
		in := baseMotivo(cod)
		in.Destinatario.NumDoc = testEmisorRUC
		in.Comprador = &DespatchDestinatarioInput{TipoDoc: "6", NumDoc: "20777777777", RznSocial: "Comprador"}
		in = conDocAduanero(in, greDocDAM, "118-2026-10-123456")
		if _, err := emitirPayload(t, in); err == nil || !strings.Contains(err.Error(), "mismo RUC del emisor") {
			t.Errorf("%s: esperaba rechazo por destinatario = emisor, got %v", cod, err)
		}
	}
}

func TestMotivo03_VentaConEntregaATerceros_LlevaComprador(t *testing.T) {
	in := baseMotivo(greMotivoVentaTerceros)
	in.Comprador = &DespatchDestinatarioInput{TipoDoc: "6", NumDoc: "20777777777", RznSocial: "Comprador SAC"}
	m := mustPayload(t, in)
	c := partyOf(m, "comprador")
	if c["tipoDoc"] != "6" || c["numDoc"] != "20777777777" || c["rznSocial"] != "Comprador SAC" {
		t.Fatalf("comprador = %v", c)
	}
	if partyOf(m, "destinatario")["numDoc"] != "20555555555" {
		t.Fatal("el destinatario debe ser quien recibe, no el comprador")
	}
	if envioOf(m)["codTraslado"] != "03" {
		t.Fatal("codTraslado 03")
	}
}

func TestMotivo03_SinCompradorOCompradorIgualDestinatario_Rechaza(t *testing.T) {
	in := baseMotivo(greMotivoVentaTerceros)
	if _, err := emitirPayload(t, in); err == nil || !strings.Contains(err.Error(), "comprador") {
		t.Fatalf("sin comprador: %v", err)
	}
	in.Comprador = &DespatchDestinatarioInput{TipoDoc: "6", NumDoc: in.Destinatario.NumDoc, RznSocial: "Igual"}
	if _, err := emitirPayload(t, in); err == nil || !strings.Contains(err.Error(), "distinto del destinatario") {
		t.Fatalf("comprador = destinatario: %v", err)
	}
}

func TestComprador_SoloEnMotivo03(t *testing.T) {
	in := baseMotivo(greMotivoVenta)
	in.Comprador = &DespatchDestinatarioInput{TipoDoc: "6", NumDoc: "20777777777", RznSocial: "Comprador"}
	if m := mustPayload(t, in); m["comprador"] != nil {
		t.Fatal("un comprador enviado con otro motivo no debe viajar al XML")
	}
}

func TestMotivo07_RecojoBienesTransformados_DestinatarioEmpresaYProveedorTercero(t *testing.T) {
	in := baseMotivo(greMotivoRecojoTransformado)
	in.Destinatario = DespatchDestinatarioInput{TipoDoc: "6", NumDoc: "20999000111", RznSocial: "Cualquiera"} // el servidor lo pisa
	in.Tercero = &DespatchDestinatarioInput{TipoDoc: "6", NumDoc: "20444444444", RznSocial: "Taller SAC"}
	m := mustPayload(t, in)
	if d := partyOf(m, "destinatario"); d["numDoc"] != testEmisorRUC || d["rznSocial"] != testEmisorRazon {
		t.Fatalf("destinatario debe ser la empresa: %v", d)
	}
	if tr := partyOf(m, "tercero"); tr["numDoc"] != "20444444444" {
		t.Fatalf("tercero = %v", tr)
	}
	in.Tercero = nil
	if _, err := emitirPayload(t, in); err == nil || !strings.Contains(err.Error(), "proveedor") {
		t.Fatalf("sin proveedor: %v", err)
	}
}

func TestMotivo02_CompraSigueIgual(t *testing.T) {
	in := baseMotivo(greMotivoCompra)
	in.Tercero = &DespatchDestinatarioInput{TipoDoc: "6", NumDoc: "20444444444", RznSocial: "Proveedor SAC"}
	m := mustPayload(t, in)
	if partyOf(m, "destinatario")["numDoc"] != testEmisorRUC || partyOf(m, "tercero")["numDoc"] != "20444444444" {
		t.Fatalf("compra: %v", m)
	}
}

func TestMotivo18_Itinerante_DestinatarioEmpresaSinTerceroNiCodLocal(t *testing.T) {
	in := baseMotivo(greMotivoItinerante)
	in.Tercero = &DespatchDestinatarioInput{TipoDoc: "6", NumDoc: "20444444444", RznSocial: "X"}
	m := mustPayload(t, in)
	if partyOf(m, "destinatario")["numDoc"] != testEmisorRUC {
		t.Fatal("destinatario = empresa")
	}
	if m["tercero"] != nil {
		t.Fatal("el itinerante no lleva tercero")
	}
	env := envioOf(m)
	for _, k := range []string{"partida", "llegada"} {
		if _, ok := env[k].(map[string]interface{})["codLocal"]; ok {
			t.Fatalf("%s: el itinerante no lleva establecimiento anexo", k)
		}
	}
}

func TestMotivo08_Importacion_RequiereDAMoDS(t *testing.T) {
	in := baseMotivo(greMotivoImportacion)
	in.Tercero = &DespatchDestinatarioInput{TipoDoc: "6", NumDoc: "20444444444", RznSocial: "X"}
	if _, err := emitirPayload(t, in); err == nil || !strings.Contains(err.Error(), "DAM") {
		t.Fatalf("sin DAM: %v", err)
	}
	m := mustPayload(t, conDocAduanero(in, greDocDAM, "118-2026-10-123456"))
	if partyOf(m, "destinatario")["numDoc"] != testEmisorRUC {
		t.Fatal("importación: destinatario = importador (empresa)")
	}
	if m["tercero"] != nil {
		t.Fatal("importación no lleva tercero")
	}
	docs := addDocsOf(m)
	if len(docs) != 1 || docs[0]["tipo"] != "50" || docs[0]["nro"] != "118-2026-10-123456" {
		t.Fatalf("addDocs = %v", docs)
	}
	if _, ok := docs[0]["emisor"]; ok {
		t.Fatal("la DAM no lleva RUC emisor")
	}
}

func TestMotivo09_Exportacion_DestinatarioExtranjeroDAMYIndicador(t *testing.T) {
	in := baseMotivo(greMotivoExportacion)
	in.Destinatario = DespatchDestinatarioInput{TipoDoc: "0", NumDoc: "US-998877", RznSocial: "Acme Inc"}
	if _, err := emitirPayload(t, in); err == nil {
		t.Fatal("exportación sin DAM/DS debía rechazarse")
	}
	in = conDocAduanero(in, greDocDS, "118-2026-40-654321")
	in.Envio.IndTrasladoTotalDAM = true
	m := mustPayload(t, in)
	if d := partyOf(m, "destinatario"); d["tipoDoc"] != "0" || d["numDoc"] != "US-998877" {
		t.Fatalf("destinatario extranjero = %v", d)
	}
	if docs := addDocsOf(m); len(docs) != 1 || docs[0]["tipo"] != "52" {
		t.Fatalf("addDocs = %v", docs)
	}
	if !hasIndicador(m, greIndTrasladoTotalDAM) {
		t.Fatal("falta el indicador de traslado total DAM/DS")
	}
	in.Envio.IndTrasladoTotalDAM = false
	if hasIndicador(mustPayload(t, in), greIndTrasladoTotalDAM) {
		t.Fatal("sin marcar, el indicador no debe viajar")
	}
}

func TestMotivo19_ZonaPrimaria_AdmiteManifiestoYPropiaEmpresa(t *testing.T) {
	in := baseMotivo(greMotivoZonaPrimaria)
	in.Destinatario.NumDoc = testEmisorRUC
	// Como el facturador anterior: el documento relacionado es opcional en zona primaria.
	if _, err := emitirPayload(t, in); err != nil {
		t.Fatalf("sin documento aduanero debe permitirse: %v", err)
	}
	m := mustPayload(t, conDocAduanero(in, greDocManifiesto, "118-2026-123456"))
	if docs := addDocsOf(m); len(docs) != 1 || docs[0]["tipo"] != "91" {
		t.Fatalf("addDocs = %v", docs)
	}
	if envioOf(m)["codTraslado"] != "19" {
		t.Fatal("codTraslado 19")
	}
}

func TestDocsAduaneros_FormatoInvalidoSeRechaza(t *testing.T) {
	for _, nro := range []string{"T001-123", "118-2026-40-012345", "118-2026-40-1234567", "ABC"} {
		in := conDocAduanero(baseMotivo(greMotivoExportacion), greDocDAM, nro)
		if _, err := emitirPayload(t, in); err == nil {
			t.Errorf("DAM %q debía rechazarse", nro)
		}
	}
}

func TestIndicadorTotalDAM_SoloEnMotivosAduaneros(t *testing.T) {
	in := baseMotivo(greMotivoVenta)
	in.Envio.IndTrasladoTotalDAM = true
	if _, err := emitirPayload(t, in); err == nil || !strings.Contains(err.Error(), "DAM") {
		t.Fatalf("indicador con venta: %v", err)
	}
}

func TestMotivosCatalogo_TodosLosDelCatalogoEstanDisponibles(t *testing.T) {
	for _, cod := range []string{"01", "02", "03", "04", "05", "06", "07", "08", "09", "13", "14", "17", "18", "19"} {
		if _, ok := greMotivosSoportados[cod]; !ok {
			t.Errorf("motivo %s no disponible", cod)
		}
	}
	for _, cod := range []string{"10", "11", "12", "15", "16", "99"} {
		in := CreateDespatchInput{Envio: DespatchEnvioInput{CodTraslado: cod}}
		if normalizeDespatchMotivo(&in, "09") == nil {
			t.Errorf("motivo %s no existe para la guía remitente", cod)
		}
	}
}

// SUNAT beta rechazó la guía 17 con 3417 cuando quien transforma iba con DNI (demo, 14-dic-2026).
func TestMotivo17_Transformacion_ExigeRucEnElDestinatario(t *testing.T) {
	dni := baseMotivo(greMotivoTransformacion)
	dni.Destinatario.TipoDoc = "1"
	dni.Destinatario.NumDoc = "71234567"
	if _, err := emitirPayload(t, dni); err == nil || !strings.Contains(err.Error(), "RUC") {
		t.Fatalf("con DNI debía rechazarse por RUC, err = %v", err)
	}
	ruc := baseMotivo(greMotivoTransformacion)
	ruc.Destinatario.TipoDoc = "6"
	if m, err := emitirPayload(t, ruc); err != nil {
		t.Fatalf("con RUC debía pasar: %v", err)
	} else if partyOf(m, "destinatario")["tipoDoc"] != "6" {
		t.Errorf("destinatario = %v", partyOf(m, "destinatario"))
	}
}

// SUNAT beta: la DS de régimen 10 en una exportación se rechazó con 3441; la importación lleva 10 y la exportación 40.
func TestDocsAduaneros_RegimenSegunMotivo(t *testing.T) {
	exp := conDocAduanero(baseMotivo(greMotivoExportacion), greDocDS, "118-2026-10-654321")
	if _, err := emitirPayload(t, exp); err == nil || !strings.Contains(err.Error(), "régimen") {
		t.Fatalf("exportación con régimen 10 debía rechazarse: %v", err)
	}
	imp := baseMotivo(greMotivoImportacion)
	imp.Destinatario.NumDoc = testEmisorRUC
	if _, err := emitirPayload(t, conDocAduanero(imp, greDocDAM, "118-2026-40-123457")); err == nil || !strings.Contains(err.Error(), "régimen") {
		t.Fatalf("importación con régimen 40 debía rechazarse: %v", err)
	}
	if _, err := emitirPayload(t, conDocAduanero(imp, greDocDAM, "118-2026-10-1")); err != nil {
		t.Fatalf("correlativo de 1 dígito es válido: %v", err)
	}
}

func TestMotivo19_ZonaPrimaria_AdmiteCitaPortuaria92(t *testing.T) {
	in := baseMotivo(greMotivoZonaPrimaria)
	in.Destinatario.NumDoc = testEmisorRUC
	m := mustPayload(t, conDocConEmisor(in, greDocCitaPortuaria, "CITA-2026-0001", "20509076175"))
	docs := addDocsOf(m)
	if len(docs) != 1 || docs[0]["tipo"] != "92" || docs[0]["emisor"] != "20509076175" {
		t.Fatalf("addDocs = %v", docs)
	}
	if _, err := emitirPayload(t, conDocAduanero(in, greDocCitaPortuaria, "CITA-2026-0001")); err == nil {
		t.Fatal("la cita 92 exige RUC del administrador portuario")
	}
	if _, err := emitirPayload(t, conDocAduanero(in, "80", "118-2026-123456")); err == nil {
		t.Fatal("el código 80 no existe en el catálogo 61")
	}
}

// SUNAT beta 3365: la importación necesita el establecimiento anexo del punto de partida.
func TestMotivo08_Importacion_PartidaConRucYCodigoAnexo(t *testing.T) {
	in := baseMotivo(greMotivoImportacion)
	in.Destinatario.NumDoc = testEmisorRUC
	in = conDocAduanero(in, greDocDAM, "118-2026-10-123457")
	in.Envio.PartidaRuc = "20555555555"
	m := mustPayload(t, in)
	p := envioOf(m)["partida"].(map[string]interface{})
	if p["ruc"] != "20555555555" || p["codLocal"] != "0000" {
		t.Fatalf("partida = %v", p)
	}
	in.Envio.PartidaRuc = "123"
	if _, err := emitirPayload(t, in); err == nil {
		t.Fatal("RUC de partida inválido debía rechazarse")
	}
}

func TestUnidadCatalogo65EnMotivosAduaneros(t *testing.T) {
	for _, m := range []string{greMotivoImportacion, greMotivoExportacion, greMotivoZonaPrimaria} {
		if got := despatchUnidadParaMotivo("NIU", m, "09"); got != "U" {
			t.Errorf("%s: NIU debía pasar a U, got %s", m, got)
		}
		if got := despatchUnidadParaMotivo("KGM", m, "09"); got != "KGM" {
			t.Errorf("%s: KGM se respeta, got %s", m, got)
		}
	}
	if got := despatchUnidadParaMotivo("NIU", greMotivoVenta, "09"); got != "NIU" {
		t.Errorf("venta conserva NIU, got %s", got)
	}
}

// SUNAT beta 3369: la exportación necesita RUC y anexo del punto de llegada.
func TestMotivo09_Exportacion_LlegadaConRucYCodigoAnexo(t *testing.T) {
	in := conDocAduanero(baseMotivo(greMotivoExportacion), greDocDAM, "118-2026-40-654321")
	in.Envio.LlegadaRuc = "20555555555"
	m := mustPayload(t, in)
	l := envioOf(m)["llegada"].(map[string]interface{})
	if l["ruc"] != "20555555555" || l["codLocal"] != "0000" {
		t.Fatalf("llegada = %v", l)
	}
	in.Envio.LlegadaRuc = "12"
	if _, err := emitirPayload(t, in); err == nil {
		t.Fatal("RUC de llegada inválido debía rechazarse")
	}
}
