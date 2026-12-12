package service

import (
	"testing"

	"tukifac/pkg/database"
)

func TestBulkImport_InitialStockRegistersKardex(t *testing.T) {
	db := setupProductServiceTestDB(t)
	if err := db.AutoMigrate(
		&database.TenantBranch{},
		&database.TenantProductStock{},
		&database.TenantStockMovement{},
		// Todo movimiento de kardex resuelve su tipo de operación en este catálogo.
		&database.TenantInventoryOperationType{},
	); err != nil {
		t.Fatal(err)
	}
	if err := database.SeedInventoryOperationTypes(db); err != nil {
		t.Fatal(err)
	}
	branch := database.TenantBranch{Name: "Local 1", Active: true, IsMain: true}
	if err := db.Create(&branch).Error; err != nil {
		t.Fatal(err)
	}

	svc := NewProductService(db)
	res, err := svc.BulkImportRestaurant([]BulkImportItem{
		{
			RowNumber:       2,
			Name:            "Plato con stock",
			SalePrice:       10,
			ManageStock:     true,
			InitialStock:    50,
			PreparationArea: "cocina",
		},
	}, branch.ID, 1)
	if err != nil {
		t.Fatalf("BulkImportRestaurant: %v", err)
	}
	if res.Created != 1 {
		t.Fatalf("created: got %d, want 1", res.Created)
	}
	if res.StockRegistered != 1 {
		t.Fatalf("stock_registered: got %d, want 1", res.StockRegistered)
	}

	var stock database.TenantProductStock
	if err := db.Where("branch_id = ?", branch.ID).First(&stock).Error; err != nil {
		t.Fatalf("stock row: %v", err)
	}
	if stock.Quantity != 50 {
		t.Fatalf("quantity: got %v, want 50", stock.Quantity)
	}

	var movement database.TenantStockMovement
	if err := db.Where("branch_id = ? AND reference = ?", branch.ID, "STOCK_INICIAL").First(&movement).Error; err != nil {
		t.Fatalf("movement: %v", err)
	}
	if movement.Quantity != 50 || movement.Type != "in" {
		t.Fatalf("movement: type=%s qty=%v", movement.Type, movement.Quantity)
	}
	if movement.Balance != 50 {
		t.Fatalf("balance: got %v, want 50", movement.Balance)
	}
}

func TestBulkImport_InitialStockWithoutManageStockFailsRow(t *testing.T) {
	db := setupProductServiceTestDB(t)
	if err := db.AutoMigrate(&database.TenantBranch{}); err != nil {
		t.Fatal(err)
	}
	branch := database.TenantBranch{Name: "Local 1", Active: true, IsMain: true}
	if err := db.Create(&branch).Error; err != nil {
		t.Fatal(err)
	}

	svc := NewProductService(db)
	res, err := svc.BulkImportRestaurant([]BulkImportItem{
		{
			RowNumber:    2,
			Name:         "Plato test",
			SalePrice:    10,
			ManageStock:  false,
			InitialStock: 12,
		},
	}, branch.ID, 1)
	if err != nil {
		t.Fatalf("BulkImportRestaurant: %v", err)
	}
	if res.Created != 0 {
		t.Fatalf("created: got %d, want 0", res.Created)
	}
	if len(res.Failed) != 1 {
		t.Fatalf("failed count: got %d, want 1", len(res.Failed))
	}
	if res.Failed[0].Error != InitialStockRequiresManageStock {
		t.Fatalf("error: got %q", res.Failed[0].Error)
	}
}

func TestBulkImport_CatalogManageStockCreatesBranchLinkAtZero(t *testing.T) {
	db := setupProductServiceTestDB(t)
	if err := db.AutoMigrate(
		&database.TenantBranch{},
		&database.TenantProductStock{},
	); err != nil {
		t.Fatal(err)
	}
	branch := database.TenantBranch{Name: "Local 1", Active: true, IsMain: true}
	if err := db.Create(&branch).Error; err != nil {
		t.Fatal(err)
	}

	svc := NewProductService(db)
	res, err := svc.BulkImportCatalog([]BulkImportItem{
		{
			RowNumber:   2,
			Name:        "Producto catálogo",
			Code:        "CAT-001",
			SalePrice:   10,
			ManageStock: true,
		},
	}, branch.ID, 1)
	if err != nil {
		t.Fatalf("BulkImportCatalog: %v", err)
	}
	if res.Created != 1 {
		t.Fatalf("created: got %d, want 1", res.Created)
	}

	var stock database.TenantProductStock
	if err := db.Where("branch_id = ?", branch.ID).First(&stock).Error; err != nil {
		t.Fatalf("stock row: %v", err)
	}
	if stock.Quantity != 0 {
		t.Fatalf("quantity: got %v, want 0", stock.Quantity)
	}
}

// TestBulkImportCatalog_BrandNameFindOrCreate cubre la columna opcional "marca" de la plantilla
// de Excel: crea la marca si no existe, reutiliza la existente (case-insensitive) sin duplicar,
// y no borra la marca de un producto existente si la fila no trae el dato (igual que category_name).
func TestBulkImportCatalog_BrandNameFindOrCreate(t *testing.T) {
	db := setupProductServiceTestDB(t)
	svc := NewProductService(db)

	res, err := svc.BulkImportCatalog([]BulkImportItem{
		{RowNumber: 2, Name: "Zapatilla A", Code: "BR-001", SalePrice: 10, BrandName: "Nike"},
		{RowNumber: 3, Name: "Zapatilla B", Code: "BR-002", SalePrice: 12, BrandName: "nike"}, // mismo nombre, otra capitalización
		{RowNumber: 4, Name: "Polo sin marca", Code: "BR-003", SalePrice: 8},
	}, 0, 1)
	if err != nil {
		t.Fatalf("BulkImportCatalog: %v", err)
	}
	if len(res.Failed) != 0 {
		t.Fatalf("failed: %+v", res.Failed)
	}
	if res.Created != 3 {
		t.Fatalf("created: got %d, want 3", res.Created)
	}

	var brands []database.TenantBrand
	if err := db.Find(&brands).Error; err != nil {
		t.Fatal(err)
	}
	if len(brands) != 1 {
		t.Fatalf("marcas creadas: got %d, want 1 (no debe duplicar por mayúsculas)", len(brands))
	}
	if brands[0].Name != "Nike" {
		t.Fatalf("nombre de marca: got %q, want %q (conserva la primera capitalización)", brands[0].Name, "Nike")
	}

	var p1, p2, p3 database.TenantProduct
	db.Where("code = ?", "BR-001").First(&p1)
	db.Where("code = ?", "BR-002").First(&p2)
	db.Where("code = ?", "BR-003").First(&p3)
	if p1.BrandID == nil || *p1.BrandID != brands[0].ID {
		t.Fatalf("producto BR-001 no vinculado a la marca: %+v", p1.BrandID)
	}
	if p2.BrandID == nil || *p2.BrandID != brands[0].ID {
		t.Fatalf("producto BR-002 no vinculado a la misma marca (case-insensitive): %+v", p2.BrandID)
	}
	if p3.BrandID != nil {
		t.Fatalf("producto BR-003 no debía tener marca: %+v", p3.BrandID)
	}

	// Actualizar BR-001 sin mandar brand_name no debe borrar la marca ya asignada.
	res2, err := svc.BulkImportCatalog([]BulkImportItem{
		{RowNumber: 2, Name: "Zapatilla A", Code: "BR-001", SalePrice: 15},
	}, 0, 1)
	if err != nil {
		t.Fatalf("BulkImportCatalog (update): %v", err)
	}
	if res2.Updated != 1 {
		t.Fatalf("updated: got %d, want 1", res2.Updated)
	}
	db.Where("code = ?", "BR-001").First(&p1)
	if p1.BrandID == nil || *p1.BrandID != brands[0].ID {
		t.Fatalf("marca no debía perderse al actualizar sin brand_name: %+v", p1.BrandID)
	}
}

// Fase 2: un producto nuevo con stock y sin columna «sucursales» (= todas) queda con fila de stock en 0 en CADA sucursal
// activa, para verse en todas; el stock real y el kardex solo están en la sucursal del import.
func TestBulkImportCatalog_NewStockProductGetsZeroRowsInAllBranches(t *testing.T) {
	db := setupProductServiceTestDB(t)
	if err := db.AutoMigrate(&database.TenantBranch{}, &database.TenantProductStock{}, &database.TenantStockMovement{}, &database.TenantInventoryOperationType{}); err != nil {
		t.Fatal(err)
	}
	if err := database.SeedInventoryOperationTypes(db); err != nil {
		t.Fatal(err)
	}
	b1 := database.TenantBranch{Name: "Principal", Active: true, IsMain: true}
	b2 := database.TenantBranch{Name: "Norte", Active: true}
	if err := db.Create(&b1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&b2).Error; err != nil {
		t.Fatal(err)
	}
	b3 := database.TenantBranch{Name: "Cerrada", Active: true}
	if err := db.Create(&b3).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&b3).Update("active", false).Error; err != nil {
		t.Fatal(err)
	}

	// Importa a Norte (no es la principal).
	res, err := NewProductService(db).BulkImportCatalog([]BulkImportItem{
		{RowNumber: 2, Name: "Con stock", Code: "T-ALL", SalePrice: 5, ManageStock: true, InitialStock: 9},
	}, b2.ID, 1)
	if err != nil || res.Created != 1 || len(res.Failed) != 0 {
		t.Fatalf("import: %+v %v", res, err)
	}
	var p database.TenantProduct
	if err := db.Where("code = ?", "T-ALL").First(&p).Error; err != nil {
		t.Fatal(err)
	}
	qty := func(b uint) (float64, bool) {
		var st database.TenantProductStock
		if err := db.Where("product_id = ? AND branch_id = ?", p.ID, b).First(&st).Error; err != nil {
			return 0, false
		}
		return st.Quantity, true
	}
	if q, ok := qty(b2.ID); !ok || q != 9 {
		t.Fatalf("Norte: got %v ok=%v, want 9", q, ok)
	}
	if q, ok := qty(b1.ID); !ok || q != 0 {
		t.Fatalf("Principal debía tener fila en 0: got %v ok=%v", q, ok)
	}
	if _, ok := qty(b3.ID); ok {
		t.Fatalf("la sucursal inactiva no debe recibir fila")
	}
	var moves int64
	db.Model(&database.TenantStockMovement{}).Where("product_id = ?", p.ID).Count(&moves)
	if moves != 1 {
		t.Fatalf("kardex: got %d movimientos, want 1 (solo el de la sucursal del import)", moves)
	}

	// Reimportar el producto existente no crea filas nuevas ni toca otras sucursales.
	b4 := database.TenantBranch{Name: "Nueva", Active: true}
	if err := db.Create(&b4).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := NewProductService(db).BulkImportCatalog([]BulkImportItem{
		{RowNumber: 2, Name: "Con stock", Code: "T-ALL", SalePrice: 5, ManageStock: true, InitialStock: 3},
	}, b2.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, ok := qty(b4.ID); ok {
		t.Fatalf("un producto existente no debe recibir filas en otras sucursales")
	}
}

// Con lista explícita de sucursales no se crean filas en las demás (manda la asignación).
func TestBulkImportCatalog_ExplicitBranchesNoExtraRows(t *testing.T) {
	db := setupProductServiceTestDB(t)
	if err := db.AutoMigrate(&database.TenantBranch{}, &database.TenantProductStock{}, &database.TenantStockMovement{}, &database.TenantInventoryOperationType{}, &database.TenantProductBranch{}); err != nil {
		t.Fatal(err)
	}
	if err := database.SeedInventoryOperationTypes(db); err != nil {
		t.Fatal(err)
	}
	b1 := database.TenantBranch{Name: "Principal", Active: true, IsMain: true}
	b2 := database.TenantBranch{Name: "Norte", Active: true}
	db.Create(&b1)
	db.Create(&b2)
	names := "Norte"
	if _, err := NewProductService(db).BulkImportCatalog([]BulkImportItem{
		{RowNumber: 2, Name: "Solo norte", Code: "T-N", SalePrice: 5, ManageStock: true, InitialStock: 2, BranchNames: &names},
	}, b2.ID, 1); err != nil {
		t.Fatal(err)
	}
	var p database.TenantProduct
	db.Where("code = ?", "T-N").First(&p)
	var n int64
	db.Model(&database.TenantProductStock{}).Where("product_id = ? AND branch_id = ?", p.ID, b1.ID).Count(&n)
	if n != 0 {
		t.Fatalf("no debía crear fila en Principal")
	}
}
