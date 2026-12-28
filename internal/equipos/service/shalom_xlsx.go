package service

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// Plantilla oficial de Shalom «Pro Masivo». El archivo que se exporta es ESTA plantilla con las filas rellenadas:
// se conservan hojas ocultas, listas desplegables, fórmulas, estilos y la protección de la hoja.
// Para actualizarla (Shalom agrega agencias): reemplazar el .xlsx con el nuevo, sin datos en las filas, y correr
// las pruebas, que comprueban que las columnas, las listas y las medidas sigan siendo las esperadas.
//
//go:embed templates/shalom_pro_masivo.xlsx
var shalomTemplateXLSX []byte

const (
	shalomDataSheet    = "xl/worksheets/sheet1.xml" // «Hoja1»: la que se llena
	shalomCatalogSheet = "xl/worksheets/sheet3.xml" // «Hoja2»: agencias (B origen, C destino) y declaraciones (K)
	shalomSharedPath   = "xl/sharedStrings.xml"

	shalomFirstRow = 2
	shalomLastRow  = 499 // última fila con fórmulas y listas en la plantilla
	// ShalomMaxRows pedidos que caben en una plantilla.
	ShalomMaxRows = shalomLastRow - shalomFirstRow + 1
)

// ShalomPackage un valor de la lista MERCADERIA con las medidas que calculan las fórmulas de la plantilla.
type ShalomPackage struct {
	Name   string  `json:"name"`
	Height float64 `json:"height"`
	Width  float64 `json:"width"`
	Length float64 `json:"length"`
	Weight float64 `json:"weight"`
}

var shalomPackages = []ShalomPackage{
	{"SOBRE", 0.1, 0.1, 0.15, 0},
	{"PAQUETE XXS", 0.15, 0.1, 0.1, 0.25},
	{"PAQUETE XS", 0.2, 0.15, 0.12, 0.5},
	{"PAQUETE S", 0.3, 0.3, 0.12, 2},
	{"PAQUETE M", 0.3, 0.24, 0.2, 5},
	{"PAQUETE L", 0.42, 0.3, 0.23, 10},
}

func shalomPackageByName(name string) (ShalomPackage, bool) {
	for _, p := range shalomPackages {
		if p.Name == name {
			return p, true
		}
	}
	return ShalomPackage{}, false
}

type shalomCatalog struct {
	origins      map[string]string // clave normalizada → texto exacto de la plantilla
	destinations map[string]string
	declarations []string
}

// shalomKey compara nombres de agencia sin distinguir mayúsculas, tildes ni espacios repetidos.
func shalomKey(s string) string {
	return foldText(strings.ReplaceAll(s, "\u00a0", " "))
}

// match devuelve el nombre exacto de la plantilla para una agencia del panel, o false si no está en la lista.
// Las agencias sincronizadas como «DEPARTAMENTO / PROVINCIA / DISTRITO / LOCAL» se buscan por LOCAL.
func shalomMatch(list map[string]string, name string) (string, bool) {
	if v, ok := list[shalomKey(name)]; ok {
		return v, true
	}
	if parts := strings.Split(name, " / "); len(parts) >= 4 {
		v, ok := list[shalomKey(parts[len(parts)-1])]
		return v, ok
	}
	return "", false
}

var loadShalomCatalog = sync.OnceValues(func() (*shalomCatalog, error) {
	files, err := readZip(shalomTemplateXLSX)
	if err != nil {
		return nil, err
	}
	cells, err := readSheetCells(files[shalomCatalogSheet], files[shalomSharedPath])
	if err != nil {
		return nil, err
	}
	c := &shalomCatalog{origins: map[string]string{}, destinations: map[string]string{}}
	for _, cell := range cells {
		switch {
		case cell.value == "":
		case cell.col == "B":
			c.origins[shalomKey(cell.value)] = cell.value
		case cell.col == "C" && cell.row > 1:
			c.destinations[shalomKey(cell.value)] = cell.value
		case cell.col == "K" && cell.row > 1:
			c.declarations = append(c.declarations, cell.value)
		}
	}
	if len(c.origins) == 0 || len(c.destinations) == 0 || len(c.declarations) == 0 {
		return nil, fmt.Errorf("la plantilla de Shalom no tiene sus listas")
	}
	return c, nil
})

type zipFile struct {
	name string
	data []byte
}

func readZip(b []byte) (map[string][]byte, error) {
	list, err := readZipOrdered(b)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(list))
	for _, f := range list {
		out[f.name] = f.data
	}
	return out, nil
}

func readZipOrdered(b []byte) ([]zipFile, error) {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, err
	}
	var out []zipFile
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, err
		}
		out = append(out, zipFile{f.Name, data})
	}
	return out, nil
}

type sheetCell struct {
	col     string
	row     int
	value   string
	formula string
	style   string
	kind    string
}

var cellRefRe = regexp.MustCompile(`^([A-Z]+)(\d+)$`)

// readSheetCells lee las celdas de una hoja resolviendo los textos compartidos (en orden del archivo).
func readSheetCells(sheet, shared []byte) ([]sheetCell, error) {
	var sst struct {
		SI []struct {
			T string   `xml:"t"`
			R []string `xml:"r>t"`
		} `xml:"si"`
	}
	if err := xml.Unmarshal(shared, &sst); err != nil {
		return nil, err
	}
	var ws struct {
		Cells []struct {
			R string `xml:"r,attr"`
			S string `xml:"s,attr"`
			T string `xml:"t,attr"`
			V string `xml:"v"`
			F string `xml:"f"`
		} `xml:"sheetData>row>c"`
	}
	if err := xml.Unmarshal(sheet, &ws); err != nil {
		return nil, err
	}
	out := make([]sheetCell, 0, len(ws.Cells))
	for _, c := range ws.Cells {
		m := cellRefRe.FindStringSubmatch(c.R)
		if m == nil {
			return nil, fmt.Errorf("celda sin referencia en la plantilla")
		}
		row, _ := strconv.Atoi(m[2])
		v := c.V
		if c.T == "s" {
			i, err := strconv.Atoi(c.V)
			if err != nil || i < 0 || i >= len(sst.SI) {
				return nil, fmt.Errorf("texto compartido inválido en %s", c.R)
			}
			v = sst.SI[i].T + strings.Join(sst.SI[i].R, "")
		}
		out = append(out, sheetCell{col: m[1], row: row, value: v, formula: c.F, style: c.S, kind: c.T})
	}
	return out, nil
}

// shalomLine una fila ya validada de la hoja a llenar.
type shalomLine struct {
	recipientDoc, phone, origin, destination, declaration string
	pkg                                                   ShalomPackage
	quantity                                              int
}

type cellWrite struct {
	text   *string
	number *float64
}

var (
	xlsxCellRe    = regexp.MustCompile(`<c r="([A-Z]+[0-9]+)"((?: [a-z]+="[^"]*")*?)(?:/>|>(.*?)</c>)`)
	xlsxStyleRe   = regexp.MustCompile(` s="\d+"`)
	xlsxFormulaRe = regexp.MustCompile(`<f>.*?</f>`)
	sstCountRe    = regexp.MustCompile(` (count|uniqueCount)="\d+"`)
)

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// buildShalomXLSX devuelve la plantilla con una fila por envío, desde la fila 2.
// NRO GRR (E), CONTACTO (C) y TELF. CONTACTO (D) van vacíos: el pedido no tiene esos datos.
func buildShalomXLSX(lines []shalomLine) ([]byte, error) {
	if len(lines) == 0 || len(lines) > ShalomMaxRows {
		return nil, fmt.Errorf("la plantilla de Shalom admite de 1 a %d filas", ShalomMaxRows)
	}
	files, err := readZipOrdered(shalomTemplateXLSX)
	if err != nil {
		return nil, err
	}

	writes := map[string]cellWrite{}
	for i, l := range lines {
		row := strconv.Itoa(shalomFirstRow + i)
		text := func(col, v string) {
			if v != "" {
				writes[col+row] = cellWrite{text: &v}
			}
		}
		number := func(col string, v float64) { writes[col+row] = cellWrite{number: &v} }
		text("A", l.recipientDoc)
		text("B", l.phone)
		text("F", l.origin)
		text("G", l.destination)
		text("H", l.pkg.Name)
		number("I", l.pkg.Height)
		number("J", l.pkg.Width)
		number("K", l.pkg.Length)
		number("L", l.pkg.Weight)
		number("M", float64(l.quantity))
		text("N", l.declaration)
	}

	// Los textos van a la tabla compartida, como los guarda Excel (así un DNI con cero inicial no se pierde).
	var shared, sheet *zipFile
	for i := range files {
		switch files[i].name {
		case shalomSharedPath:
			shared = &files[i]
		case shalomDataSheet:
			sheet = &files[i]
		}
	}
	if shared == nil || sheet == nil {
		return nil, fmt.Errorf("la plantilla de Shalom está incompleta")
	}
	nextString := bytes.Count(shared.data, []byte("<si>"))
	index := map[string]int{}
	var added strings.Builder
	stringIndex := func(v string) int {
		if i, ok := index[v]; ok {
			return i
		}
		i := nextString
		nextString++
		index[v] = i
		added.WriteString(`<si><t xml:space="preserve">` + xmlEscape(v) + `</t></si>`)
		return i
	}

	written := 0
	sheet.data = xlsxCellRe.ReplaceAllFunc(sheet.data, func(m []byte) []byte {
		g := xlsxCellRe.FindSubmatch(m)
		ref := string(g[1])
		w, ok := writes[ref]
		if !ok {
			return m
		}
		written++
		style := xlsxStyleRe.FindString(string(g[2]))
		formula := xlsxFormulaRe.FindString(string(g[3]))
		if w.number != nil {
			return []byte(`<c r="` + ref + `"` + style + `>` + formula + `<v>` + strconv.FormatFloat(*w.number, 'f', -1, 64) + `</v></c>`)
		}
		return []byte(`<c r="` + ref + `"` + style + ` t="s"><v>` + strconv.Itoa(stringIndex(*w.text)) + `</v></c>`)
	})
	if written != len(writes) {
		return nil, fmt.Errorf("la plantilla de Shalom cambió: se escribieron %d de %d celdas", written, len(writes))
	}

	sst := sstCountRe.ReplaceAllString(string(shared.data), "") // count/uniqueCount son opcionales
	end := strings.LastIndex(sst, "</sst>")
	if end < 0 {
		return nil, fmt.Errorf("la tabla de textos de la plantilla no es válida")
	}
	shared.data = []byte(sst[:end] + added.String() + sst[end:])

	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, f := range files {
		w, err := zw.Create(f.name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
