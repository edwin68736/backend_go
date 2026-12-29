package service

import (
	"strings"
	"testing"

	"tukifac/pkg/database"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestSetBranchTradeName(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:branch_trade_name?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&database.TenantBranch{}); err != nil {
		t.Fatal(err)
	}
	b := database.TenantBranch{Name: "Principal", IsMain: true, Active: true}
	db.Create(&b)
	svc := NewCompanyService(db)
	if err := svc.SetBranchTradeName(b.ID, "  Mi Tienda  "); err != nil {
		t.Fatal(err)
	}
	// Editar la sucursal sin mandar el nombre comercial no lo borra.
	if err := svc.UpdateBranch(b.ID, "Principal", "Av. 1", "", "", true); err != nil {
		t.Fatal(err)
	}
	db.First(&b, b.ID)
	if b.TradeName != "Mi Tienda" {
		t.Fatalf("nombre comercial %q", b.TradeName)
	}
	if err := svc.SetBranchTradeName(b.ID, strings.Repeat("ñ", 256)); err == nil {
		t.Fatal("256 caracteres debía fallar")
	}
}
