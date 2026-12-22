package service

import (
	"testing"

	"tukifac/pkg/database"
)

func TestBarcodeCandidates_UPC12ToEAN13(t *testing.T) {
	cands := BarcodeCandidates("123456789012")
	found := false
	for _, c := range cands {
		if c == "0123456789012" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected EAN-13 variant with leading 0, got %v", cands)
	}
}

func TestBarcodeCandidates_stripsControlChars(t *testing.T) {
	cands := BarcodeCandidates("775123\x0d")
	if len(cands) == 0 || cands[0] != "775123" {
		t.Fatalf("unexpected candidates: %v", cands)
	}
}

// Regresión (tenant con el catálogo marcado como carta de Carabayllo): el escáner de ventas (ERP) en otra sucursal
// debe encontrar el producto aunque tenga sucursal dueña; en Tukichef (carta) sigue siendo exclusivo de su sucursal.
func TestFindProductByBarcodeScoped_DuenaSoloEnRestaurante(t *testing.T) {
	db := setupProductBranchTestDB(t, true)
	p := database.TenantProduct{Code: "7750540983723", Name: "FLOR GRANDE", Type: "product", Unit: "NIU",
		ManageStock: true, Active: true, IsRestaurant: true, BranchID: 1}
	if err := db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewProductService(db)

	// ERP, sucursal 2 (stock allí): lo encuentra.
	got, err := svc.FindProductByBarcodeScoped("7750540983723", 2, false)
	if err != nil || got == nil || got.ID != p.ID {
		t.Fatalf("ERP en sucursal 2 debe encontrarlo: got=%v err=%v", got, err)
	}
	// ERP, sucursal dueña: también.
	if got, _ := svc.FindProductByBarcodeScoped("7750540983723", 1, false); got == nil {
		t.Fatal("ERP en la sucursal dueña debe encontrarlo")
	}
	// Tukichef (carta): exclusivo de la dueña.
	if got, _ := svc.FindProductByBarcodeScoped("7750540983723", 2, true); got != nil {
		t.Fatal("Tukichef en otra sucursal no debe verlo (carta exclusiva)")
	}
	if got, _ := svc.FindProductByBarcodeScoped("7750540983723", 1, true); got == nil {
		t.Fatal("Tukichef en la sucursal dueña debe verlo")
	}
	// El contrato anterior de FindProductByBarcode no cambia (regla de carta).
	if got, _ := svc.FindProductByBarcode("7750540983723", 2); got != nil {
		t.Fatal("FindProductByBarcode conserva la regla de carta")
	}
}
