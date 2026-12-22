package handler

import (
	"strings"
	"testing"

	"tukifac/pkg/database"
	"tukifac/pkg/database/tenantmigrations"
)

// setupSerialStock arma la base de pruebas y le agrega los tipos de operación de inventario (el stock inicial los usa).
func setupSerialStock(t *testing.T) prodIso {
	t.Helper()
	f := setupProductIsolation(t)
	if err := (tenantmigrations.V083InventoryIngressEgress{}).Up(f.db); err != nil {
		t.Fatal(err)
	}
	return f
}

// Alta de un producto con series y stock inicial: una serie por unidad, sin pasar por una compra.

func createSerialProduct(t *testing.T, f prodIso, code string, extra map[string]any) (int, string) {
	t.Helper()
	body := map[string]any{
		"name": "Celular " + code, "code": code, "type": "product", "unit": "NIU",
		"sale_price": 500, "manage_stock": true, "manage_series": true,
	}
	for k, v := range extra {
		body[k] = v
	}
	return prodReq(t, f.app, "s1", "POST", "/products", body)
}

func countRows(f prodIso, code string) (products, serials int64, stock float64) {
	var p database.TenantProduct
	if err := f.db.Where("code = ?", code).First(&p).Error; err != nil {
		return 0, 0, 0
	}
	products = 1
	f.db.Model(&database.TenantProductSerial{}).Where("product_id = ?", p.ID).Count(&serials)
	var st database.TenantProductStock
	f.db.Where("product_id = ?", p.ID).First(&st)
	return products, serials, st.Quantity
}

func TestCrearProductoConSeries_StockInicialConSeries(t *testing.T) {
	f := setupSerialStock(t)
	code, body := createSerialProduct(t, f, "CEL-OK", map[string]any{"initial_stock": 2, "initial_serials": []string{"SN-1", "SN-2"}})
	if code != 201 {
		t.Fatalf("alta: %d %s", code, body)
	}
	prods, serials, stock := countRows(f, "CEL-OK")
	if prods != 1 || serials != 2 || stock != 2 {
		t.Fatalf("productos=%d series=%d stock=%v, quiere 1/2/2", prods, serials, stock)
	}
}

func TestCrearProductoConSeries_FaltanSeriesNoCreaNada(t *testing.T) {
	f := setupSerialStock(t)
	code, body := createSerialProduct(t, f, "CEL-FALTA", map[string]any{"initial_stock": 3, "initial_serials": []string{"SN-1"}})
	if code != 400 || !strings.Contains(body, "una serie por unidad") {
		t.Fatalf("esperaba 400 por series faltantes: %d %s", code, body)
	}
	if prods, _, _ := countRows(f, "CEL-FALTA"); prods != 0 {
		t.Fatalf("no debe crearse el producto cuando faltan series")
	}
}

func TestCrearProductoConSeries_SerieRepetidaONoCreaNada(t *testing.T) {
	f := setupSerialStock(t)
	code, body := createSerialProduct(t, f, "CEL-DUP", map[string]any{"initial_stock": 2, "initial_serials": []string{"SN-1", "sn-1"}})
	if code != 400 || !strings.Contains(body, "repetida") {
		t.Fatalf("esperaba 400 por serie repetida: %d %s", code, body)
	}
	if prods, _, _ := countRows(f, "CEL-DUP"); prods != 0 {
		t.Fatalf("no debe crearse el producto")
	}
}

func TestCrearProductoConSeries_SinStockInicialSeCreaSinSeries(t *testing.T) {
	f := setupSerialStock(t)
	code, body := createSerialProduct(t, f, "CEL-VACIO", nil)
	if code != 201 {
		t.Fatalf("alta sin stock inicial: %d %s", code, body)
	}
	prods, serials, stock := countRows(f, "CEL-VACIO")
	if prods != 1 || serials != 0 || stock != 0 {
		t.Fatalf("productos=%d series=%d stock=%v, quiere 1/0/0", prods, serials, stock)
	}
}

func TestCrearProductoSinSeries_RechazaSeriesIniciales(t *testing.T) {
	f := setupSerialStock(t)
	code, body := createSerialProduct(t, f, "NOR-1", map[string]any{"manage_series": false, "initial_stock": 1, "initial_serials": []string{"X"}})
	if code != 400 || !strings.Contains(body, "no maneja series") {
		t.Fatalf("esperaba 400: %d %s", code, body)
	}
}

func TestCrearProductoSinSeries_StockInicialDeSiempreSigueIgual(t *testing.T) {
	f := setupSerialStock(t)
	code, body := createSerialProduct(t, f, "NOR-2", map[string]any{"manage_series": false, "initial_stock": 5})
	if code != 201 {
		t.Fatalf("alta normal con stock inicial: %d %s", code, body)
	}
	prods, serials, stock := countRows(f, "NOR-2")
	if prods != 1 || serials != 0 || stock != 5 {
		t.Fatalf("productos=%d series=%d stock=%v, quiere 1/0/5", prods, serials, stock)
	}
}
