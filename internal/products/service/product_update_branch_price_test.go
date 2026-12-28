package service

import (
	"testing"

	"tukifac/pkg/database"
)

// El formulario muestra el precio propio de la sucursal: al guardarlo se actualiza ese y el global queda igual.
// Antes se escribía en el global y la sucursal seguía vendiendo al precio anterior.
func TestUpdate_SalePriceGoesToBranchOverride(t *testing.T) {
	db := setupProductBranchTestDB(t, true)
	if err := db.AutoMigrate(&database.TenantProductBranchPrice{}, &database.TenantUnit{}, &database.TenantProductSaleUnit{}); err != nil {
		t.Fatal(err)
	}
	p := database.TenantProduct{Code: "PAN", Name: "Paneton", Type: "product", Unit: "NIU", SalePrice: 30, Active: true}
	if err := db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.TenantProductBranchPrice{ProductID: p.ID, BranchID: 1, SalePrice: 20, Active: true}).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewProductService(db)
	update := func(price float64, branchID uint) (global float64) {
		t.Helper()
		if _, err := svc.Update(p.ID, ProductInput{Code: "PAN", Name: "Paneton", Type: "product", Unit: "NIU", SalePrice: price, PriceBranchID: branchID}); err != nil {
			t.Fatal(err)
		}
		var got database.TenantProduct
		db.First(&got, p.ID)
		return got.SalePrice
	}
	override := func() float64 {
		var row database.TenantProductBranchPrice
		db.Where("product_id = ? AND branch_id = ?", p.ID, 1).First(&row)
		return row.SalePrice
	}

	if g := update(40, 1); g != 30 || override() != 40 {
		t.Fatalf("con precio de sucursal: global=%v sucursal=%v, se esperaba 30 y 40", g, override())
	}
	list := svc.attachCategoryNames([]database.TenantProduct{{ID: p.ID, SalePrice: 30}}, 1)
	if list[0].SalePrice != 40 || list[0].PriceBranchID != 1 {
		t.Fatalf("listado: precio=%v price_branch_id=%v", list[0].SalePrice, list[0].PriceBranchID)
	}
	// Sucursal sin precio propio y clientes anteriores (sin price_branch_id): cambia el global.
	if g := update(33, 2); g != 33 || override() != 40 {
		t.Fatalf("sucursal sin precio propio: global=%v sucursal=%v", g, override())
	}
	if g := update(35, 0); g != 35 || override() != 40 {
		t.Fatalf("sin price_branch_id: global=%v sucursal=%v", g, override())
	}
}
