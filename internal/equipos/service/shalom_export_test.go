package service

import (
	"bytes"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"tukifac/pkg/database"
)

func exportedCells(t *testing.T, file []byte) map[string]sheetCell {
	t.Helper()
	files, err := readZip(file)
	if err != nil {
		t.Fatal(err)
	}
	cells, err := readSheetCells(files[shalomDataSheet], files[shalomSharedPath])
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]sheetCell{}
	for _, c := range cells {
		out[c.col+strconv.Itoa(c.row)] = c
	}
	return out
}

func TestShalomTemplateStructure(t *testing.T) {
	cells := exportedCells(t, shalomTemplateXLSX)
	headers := []string{"DESTINATARIO (DOC)", "TELF. DESTINATARIO", "CONTACTO (DOC)", "TELF. CONTACTO", "NRO GRR", "ORIGEN", "DESTINO",
		"MERCADERIA", "ALTO", "ANCHO", "LARGO", "PESO", "CANTIDAD", "DECLARACION JURADA"}
	for i, h := range headers {
		if got := cells[string(rune('A'+i))+"1"].value; got != h {
			t.Fatalf("columna %c: %q, se esperaba %q", 'A'+i, got, h)
		}
	}
	// La plantilla guardada en el repositorio no lleva datos en las filas.
	for ref, c := range cells {
		if c.row > 1 && c.value != "" {
			t.Fatalf("la plantilla trae datos en %s", ref)
		}
	}
	// Las medidas que se escriben son las que calculan las fórmulas de la plantilla.
	ifRe := regexp.MustCompile(`IF\(H2="([^"]+)",([0-9.]+)`)
	for i, col := range []string{"I", "J", "K", "L"} {
		found := ifRe.FindAllStringSubmatch(cells[col+"2"].formula, -1)
		if len(found) != len(shalomPackages) {
			t.Fatalf("fórmula %s2: %d tamaños", col, len(found))
		}
		for j, m := range found {
			p := shalomPackages[j]
			want := []float64{p.Height, p.Width, p.Length, p.Weight}[i]
			if got, _ := strconv.ParseFloat(m[2], 64); m[1] != p.Name || got != want {
				t.Fatalf("%s: %s=%s, en el código %s=%v", col, m[1], m[2], p.Name, want)
			}
		}
	}
	names := make([]string, len(shalomPackages))
	for i, p := range shalomPackages {
		names[i] = p.Name
	}
	files, _ := readZip(shalomTemplateXLSX)
	if !bytes.Contains(files[shalomDataSheet], []byte("&quot;"+strings.Join(names, ",")+"&quot;")) &&
		!bytes.Contains(files[shalomDataSheet], []byte(`"`+strings.Join(names, ",")+`"`)) {
		t.Fatal("la lista MERCADERIA de la plantilla cambió")
	}
	cat, err := loadShalomCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.origins) < 500 || len(cat.destinations) < 500 || len(cat.declarations) != 9 {
		t.Fatalf("listas: %d orígenes, %d destinos, %d declaraciones", len(cat.origins), len(cat.destinations), len(cat.declarations))
	}
}

func TestShalomMatchAgency(t *testing.T) {
	cat, err := loadShalomCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		"TUMBES - AV ARICA": "TUMBES - AV ARICA",
		"av bolivar":        "AV  BOLIVAR", // la plantilla trae doble espacio
		"AGUAYTIA":          "AGUAYTÍA",
		"LIMA / LIMA / VILLA EL SALVADOR / AV REVOLUCIÓN": "AV REVOLUCIÓN",
	} {
		if got, ok := shalomMatch(cat.destinations, in); !ok || got != want {
			t.Errorf("%q → %q (%v), se esperaba %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"ABANCAY", "Villa María del triunfo, avenida Pachacutec", "", "SAN IGNACIO - PASAJE TRES"} {
		if got, ok := shalomMatch(cat.destinations, in); ok {
			t.Errorf("%q no debe coincidir (→ %q)", in, got)
		}
	}
}

func TestShalomPhone(t *testing.T) {
	for in, want := range map[string]string{"987654321": "987654321", "+51 987 654 321": "987654321", "51987654321": "987654321", "987-654-321": "987654321"} {
		if got, ok := shalomPhone(in); !ok || got != want {
			t.Errorf("%q → %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "12345", "054123456", "usuario_wa", "987654321 / 912345678"} {
		if _, ok := shalomPhone(in); ok {
			t.Errorf("%q no debe ser válido", in)
		}
	}
}

// shalomFixture pedidos creados y confirmados por el mismo camino que la pantalla, con agencias del catálogo.
func shalomFixture(t *testing.T) (*fixture, *database.EquipCarrierAgency, *database.EquipCarrierAgency) {
	t.Helper()
	f := newFixture(t)
	if err := f.s.db.AutoMigrate(&database.EquipCarrierAgency{}, &database.EquipProviderSettings{}); err != nil {
		t.Fatal(err)
	}
	mk := func(name string) *database.EquipCarrierAgency {
		a, err := f.s.CreateAgency(f.carrier.ID, AgencyInput{Name: name, Address: "Dirección " + name})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	origin, dest := mk("ZAMACOLA"), mk("TUMBES - AV ARICA")
	if err := f.s.db.Model(f.carrier).Update("default_origin_agency_id", origin.ID).Error; err != nil {
		t.Fatal(err)
	}
	return f, origin, dest
}

func shalomOrder(t *testing.T, f *fixture, change func(in *OrderInput)) *OrderView {
	t.Helper()
	in := f.input(1, 100)
	change(&in)
	r, err := f.s.CreateOrder(in, 1)
	if err != nil {
		t.Fatal(err)
	}
	o, err := f.s.ConfirmOrder(r.Order.ID, ConfirmInput{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	return o.Order
}

func TestShalomExport(t *testing.T) {
	f, _, dest := shalomFixture(t)
	own := shalomOrder(t, f, func(in *OrderInput) {
		in.CustomerDocNumber = "01234567" // cero inicial: debe salir como texto
		in.CustomerPhone = "+51 987 654 321"
		in.Shipment.DestinationAgencyID = &dest.ID
	})
	pickup := shalomOrder(t, f, func(in *OrderInput) {
		in.CustomerName, in.CustomerDocType, in.CustomerDocNumber = "Empresa SAC", "RUC", "20123456789"
		in.ContactDocType, in.ContactDNI, in.ContactName = "DNI", "87654321", "María Recoge"
		in.Shipment.DestinationAgencyID = &dest.ID
	})

	pre, err := f.s.ShalomExportPreview([]uint{pickup.ID, own.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range pre.Rows {
		if r.Excluded != "" || len(r.Problems) != 0 || r.Sent != "" {
			t.Fatalf("pedido %d: %+v", r.OrderNumber, r)
		}
	}

	file, err := f.s.ShalomExport([]ShalomExportRow{
		{OrderID: pickup.ID, Package: "SOBRE", Quantity: 3, Declaration: "DOCUMENTOS (USO PERSONAL)"},
		{OrderID: own.ID, Package: "PAQUETE L", Quantity: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if p := os.Getenv("SHALOM_SAMPLE_OUT"); p != "" { // para abrir el archivo a mano
		if err := os.WriteFile(p, file, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := exportedCells(t, file)
	want := map[string]string{
		// fila 2 = pedido con N° menor
		"A2": "01234567", "B2": "987654321", "C2": "", "D2": "", "E2": "", "F2": "ZAMACOLA", "G2": "TUMBES - AV ARICA",
		"H2": "PAQUETE L", "I2": "0.42", "J2": "0.3", "K2": "0.23", "L2": "10", "M2": "1", "N2": "",
		"A3": "87654321", "B3": "987654321", "F3": "ZAMACOLA", "G3": "TUMBES - AV ARICA",
		"H3": "SOBRE", "I3": "0.1", "J3": "0.1", "K3": "0.15", "L3": "0", "M3": "3", "N3": "DOCUMENTOS (USO PERSONAL)",
		"A4": "", "F4": "", "H4": "",
	}
	for ref, v := range want {
		if got[ref].value != v {
			t.Errorf("%s = %q, se esperaba %q", ref, got[ref].value, v)
		}
	}

	// Mismo archivo que la plantilla salvo las celdas escritas: estilos, fórmulas, hojas, listas y protección intactos.
	tpl := exportedCells(t, shalomTemplateXLSX)
	if len(got) != len(tpl) {
		t.Fatalf("celdas: %d, plantilla %d", len(got), len(tpl))
	}
	for ref, c := range tpl {
		if got[ref].style != c.style || got[ref].formula != c.formula {
			t.Fatalf("%s cambió de estilo o fórmula", ref)
		}
	}
	a, _ := readZipOrdered(shalomTemplateXLSX)
	b, _ := readZipOrdered(file)
	if len(a) != len(b) {
		t.Fatal("cambió el número de partes del archivo")
	}
	for i := range a {
		if a[i].name != b[i].name {
			t.Fatalf("parte %s ≠ %s", a[i].name, b[i].name)
		}
		switch a[i].name {
		case shalomSharedPath:
		case shalomDataSheet:
			tail := func(d []byte) []byte { return d[bytes.Index(d, []byte("</sheetData>")):] }
			if !bytes.Equal(tail(a[i].data), tail(b[i].data)) {
				t.Fatal("cambiaron las listas desplegables o la protección")
			}
		default:
			if !bytes.Equal(a[i].data, b[i].data) {
				t.Fatalf("cambió %s", a[i].name)
			}
		}
	}
}

func TestShalomExportReportsProblems(t *testing.T) {
	f, _, dest := shalomFixture(t)
	olva, err := f.s.CreateCarrier(CarrierInput{Code: "olva", Name: "Olva", DispatchDays: "0,1,2,3,4,5,6"})
	if err != nil {
		t.Fatal(err)
	}
	bad, err := f.s.CreateAgency(f.carrier.ID, AgencyInput{Name: "AGENCIA QUE NO EXISTE"})
	if err != nil {
		t.Fatal(err)
	}
	ok := shalomOrder(t, f, func(in *OrderInput) { in.Shipment.DestinationAgencyID = &dest.ID })
	noAgency := shalomOrder(t, f, func(in *OrderInput) { in.CustomerPhone = "" })
	unknown := shalomOrder(t, f, func(in *OrderInput) { in.Shipment.DestinationAgencyID = &bad.ID })
	other := shalomOrder(t, f, func(in *OrderInput) { in.Shipment.CarrierID = &olva.ID })
	sent := shalomOrder(t, f, func(in *OrderInput) { in.Shipment.DestinationAgencyID = &dest.ID })
	if err := f.s.db.Model(&database.EquipShipment{}).Where("order_id = ?", sent.ID).Update("guide_number", "109-ABCD").Error; err != nil {
		t.Fatal(err)
	}

	pre, err := f.s.ShalomExportPreview([]uint{ok.ID, noAgency.ID, unknown.ID, other.ID, sent.ID})
	if err != nil {
		t.Fatal(err)
	}
	by := map[uint]ShalomPreviewRow{}
	for _, r := range pre.Rows {
		by[r.OrderID] = r
	}
	has := func(id uint, sub string) {
		t.Helper()
		if !strings.Contains(strings.Join(by[id].Problems, "|"), sub) {
			t.Errorf("pedido %d: %v no contiene %q", by[id].OrderNumber, by[id].Problems, sub)
		}
	}
	has(noAgency.ID, "Falta el celular")
	has(noAgency.ID, "Falta elegir la agencia de destino del catálogo (texto actual: Agencia Lima Centro)")
	has(unknown.ID, "«AGENCIA QUE NO EXISTE» no está en la lista de Shalom")
	if by[noAgency.ID].Destination != "" || by[unknown.ID].Destination != "" {
		t.Error("no se debe inventar un destino")
	}
	if by[other.ID].Excluded != "Va por Olva, no por Shalom" {
		t.Errorf("olva: %q", by[other.ID].Excluded)
	}
	if by[sent.ID].Sent != "Ya tiene guía 109-ABCD" {
		t.Errorf("guía: %q", by[sent.ID].Sent)
	}

	row := func(id uint) ShalomExportRow { return ShalomExportRow{OrderID: id, Package: "PAQUETE S", Quantity: 1} }
	for name, rows := range map[string][]ShalomExportRow{
		"sin tamaño":       {{OrderID: ok.ID, Quantity: 1}},
		"cantidad 0":       {{OrderID: ok.ID, Package: "SOBRE"}},
		"declaración rara": {{OrderID: ok.ID, Package: "SOBRE", Quantity: 1, Declaration: "OTRA"}},
		"olva":             {row(ok.ID), row(other.ID)},
		"incompleto":       {row(ok.ID), row(unknown.ID)},
		"con guía":         {row(sent.ID)},
		"repetido":         {row(ok.ID), row(ok.ID)},
		"vacío":            {},
	} {
		if file, err := f.s.ShalomExport(rows); err == nil || !IsValidation(err) || file != nil {
			t.Errorf("%s: se esperaba un error de validación, %v", name, err)
		}
	}
	r := row(sent.ID)
	r.IncludeSent = true
	if _, err := f.s.ShalomExport([]ShalomExportRow{r}); err != nil {
		t.Errorf("con guía incluida a propósito: %v", err)
	}
}

func TestShalomXLSXFullCapacity(t *testing.T) {
	lines := make([]shalomLine, ShalomMaxRows)
	for i := range lines {
		lines[i] = shalomLine{recipientDoc: "12345678", phone: "987654321", origin: "ZAMACOLA", destination: "JAEN", pkg: shalomPackages[0], quantity: 1}
	}
	file, err := buildShalomXLSX(lines)
	if err != nil {
		t.Fatal(err)
	}
	if exportedCells(t, file)["G499"].value != "JAEN" {
		t.Fatal("la última fila no se escribió")
	}
	if _, err := buildShalomXLSX(append(lines, lines[0])); err == nil {
		t.Fatal("debe rechazar más filas que la plantilla")
	}
}

// Los pedidos creados antes de marcar el origen por defecto se guardaron sin origen: deben salir con el actual.
func TestShalomExport_origenPorDefectoEnPedidosSinOrigen(t *testing.T) {
	f, _, dest := shalomFixture(t)
	o := shalomOrder(t, f, func(in *OrderInput) {
		in.CustomerPhone = "987654321"
		in.CustomerDocNumber = "12345678"
		in.Shipment.DestinationAgencyID = &dest.ID
	})
	if err := f.s.db.Model(&database.EquipShipment{}).Where("order_id = ?", o.ID).Update("origin_agency_id", nil).Error; err != nil {
		t.Fatal(err)
	}
	pre, err := f.s.ShalomExportPreview([]uint{o.ID})
	if err != nil {
		t.Fatal(err)
	}
	if r := pre.Rows[0]; r.Origin != "ZAMACOLA" || len(r.Problems) != 0 {
		t.Fatalf("con origen por defecto: %+v", r)
	}

	if err := f.s.db.Model(f.carrier).Update("default_origin_agency_id", nil).Error; err != nil {
		t.Fatal(err)
	}
	pre, err = f.s.ShalomExportPreview([]uint{o.ID})
	if err != nil {
		t.Fatal(err)
	}
	if r := pre.Rows[0]; r.Origin != "" || len(r.Problems) != 1 {
		t.Fatalf("sin origen por defecto: %+v", r)
	}
}
