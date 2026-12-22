package service

import (
	"testing"

	"tukifac/pkg/database"
)

// Regresión: un producto con series y sin «Control stock» hacía que la compra terminara bien pero sin registrar
// stock ni series (la compra solo las guarda si el producto controla stock), y la venta decía «sin stock».
// Ahora el servidor impone la regla: series ⇒ control de stock, en alta, edición e importación.

func TestSeriesImplicaControlDeStock_Crear(t *testing.T) {
	db := setupProductServiceTestDB(t)
	svc := NewProductService(db)

	p, _, err := svc.Create(ProductInput{Name: "Celular", Type: "product", Unit: "NIU", SalePrice: 500, ManageSeries: true, ManageStock: false})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	var got database.TenantProduct
	if err := db.First(&got, p.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !got.ManageSeries || !got.ManageStock {
		t.Fatalf("series=%v stock=%v, quiere ambos true", got.ManageSeries, got.ManageStock)
	}
}

func TestSeriesImplicaControlDeStock_Editar(t *testing.T) {
	db := setupProductServiceTestDB(t)
	svc := NewProductService(db)

	p, _, err := svc.Create(ProductInput{Name: "Mouse", Type: "product", Unit: "NIU", SalePrice: 20})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if p.ManageStock || p.ManageSeries {
		t.Fatalf("el producto base no debía controlar stock ni series")
	}
	if _, err := svc.Update(p.ID, ProductInput{Name: "Mouse", Type: "product", Unit: "NIU", SalePrice: 20, ManageSeries: true, ManageStock: false}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	var got database.TenantProduct
	if err := db.First(&got, p.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !got.ManageSeries || !got.ManageStock {
		t.Fatalf("tras editar: series=%v stock=%v, quiere ambos true", got.ManageSeries, got.ManageStock)
	}
}

func TestSeriesImplicaControlDeStock_ServicioNoManejaSeries(t *testing.T) {
	// Un servicio nunca maneja series ni stock: la regla nueva no debe revivirlos.
	p := &database.TenantProduct{Type: "service", ManageSeries: true, ManageStock: false}
	normalizeProductCatalogFields(p)
	if p.ManageSeries || p.ManageStock {
		t.Fatalf("servicio: series=%v stock=%v, quiere ambos false", p.ManageSeries, p.ManageStock)
	}
}

func TestSinSeriesNoFuerzaControlDeStock(t *testing.T) {
	p := &database.TenantProduct{Type: "product", ManageSeries: false, ManageStock: false}
	normalizeProductCatalogFields(p)
	if p.ManageStock {
		t.Fatalf("sin series no debe activarse el control de stock")
	}
}

func TestBulkQuitarControlDeStock_RespetaProductosConSeries(t *testing.T) {
	db := setupProductServiceTestDB(t)
	svc := NewProductService(db)

	conSeries, _, err := svc.Create(ProductInput{Name: "Laptop", Type: "product", Unit: "NIU", SalePrice: 3000, ManageSeries: true})
	if err != nil {
		t.Fatal(err)
	}
	normal, _, err := svc.Create(ProductInput{Name: "Cable", Type: "product", Unit: "NIU", SalePrice: 5, ManageStock: true})
	if err != nil {
		t.Fatal(err)
	}
	off := false
	res, err := svc.BulkUpdateCatalog(BulkUpdateCatalogInput{ProductIDs: []uint{conSeries.ID, normal.ID}, ManageStock: &off})
	if err != nil {
		t.Fatalf("BulkUpdateCatalog: %v", err)
	}
	if res.Updated != 1 {
		t.Fatalf("actualizados %d, quiere 1 (solo el que no tiene series)", res.Updated)
	}
	var a, b database.TenantProduct
	db.First(&a, conSeries.ID)
	db.First(&b, normal.ID)
	if !a.ManageStock {
		t.Errorf("el producto con series perdió el control de stock")
	}
	if b.ManageStock {
		t.Errorf("el producto sin series debía quedar sin control de stock")
	}
}
