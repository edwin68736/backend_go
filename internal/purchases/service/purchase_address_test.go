package service

import (
	"testing"
	"time"

	salessvc "tukifac/internal/sales/service"
	"tukifac/pkg/database"
	"tukifac/pkg/tax"
)

// F5: la compra congela la dirección del proveedor elegida y la foto de impresión (PDF) la usa aunque se edite o borre después.
func TestPurchase_DireccionDelProveedorCongeladaYEnLaFotoDeImpresion(t *testing.T) {
	db := setupPurchaseServiceTestDB(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.AutoMigrate(&database.TenantContact{}, &database.TenantContactAddress{}, &database.TenantDocumentAddress{}, &database.TenantDocumentSnapshot{},
		&database.TenantSnapshotLogo{}, &database.TenantCompanyConfig{}))
	newOpenCashSession(t, db, 1, 1)
	pid := newPurchaseProduct(t, db, "P-ADDR")
	sup := database.TenantContact{Type: "supplier", DocType: "RUC", DocNumber: "20123456789", BusinessName: "Proveedor SAC", Active: true}
	must(db.Create(&sup).Error)
	must(database.SetContactPrimaryAddress(db, sup.ID, "Av. Principal 1", "150101", ""))
	second := database.TenantContactAddress{ContactID: sup.ID, Label: "Almacén", Address: "Jr. Almacén 2", Ubigeo: "150101"}
	must(db.Create(&second).Error)

	svc := NewPurchaseService(db)
	mk := func(number string, addr *uint) *database.TenantPurchase {
		p, err := svc.Create(CreatePurchaseInput{
			BranchID: 1, UserID: 1, ContactID: &sup.ID, ContactAddressID: addr, DocType: "FACTURA", Series: "F001", Number: number,
			IssueDate: time.Now(), Items: []PurchaseItemInput{{ProductID: &pid, Description: "item", Quantity: 1, UnitCost: 100, IgvAffectationType: "10"}},
			TaxConfig: tax.Config{TaxRate: 18},
		})
		must(err)
		return p
	}
	p := mk("10", &second.ID)
	must(db.Model(&database.TenantContactAddress{}).Where("id = ?", second.ID).Update("address", "Jr. Cambiada 77").Error)
	must(db.Delete(&database.TenantContactAddress{}, second.ID).Error)

	snap, _ := salessvc.EnsurePurchaseSnapshot(db, p)
	if snap.Client == nil || snap.Client.Address != "Jr. Almacén 2" {
		t.Fatalf("foto de impresión: %+v (debía llevar la dirección elegida)", snap.Client)
	}
	// Sin dirección elegida: la principal.
	p2 := mk("11", nil)
	snap2, _ := salessvc.EnsurePurchaseSnapshot(db, p2)
	if snap2.Client == nil || snap2.Client.Address != "Av. Principal 1" {
		t.Fatalf("compra sin dirección elegida: %+v", snap2.Client)
	}
	// Un id ajeno se rechaza.
	other := database.TenantContact{Type: "supplier", DocType: "RUC", DocNumber: "20131312955", BusinessName: "Otro", Active: true}
	must(db.Create(&other).Error)
	must(database.SetContactPrimaryAddress(db, other.ID, "Jr. Ajena 9", "150101", ""))
	var foreign database.TenantContactAddress
	must(db.Where("contact_id = ?", other.ID).First(&foreign).Error)
	if _, err := svc.Create(CreatePurchaseInput{BranchID: 1, UserID: 1, ContactID: &sup.ID, ContactAddressID: &foreign.ID, DocType: "FACTURA",
		Series: "F001", Number: "12", IssueDate: time.Now(),
		Items:     []PurchaseItemInput{{ProductID: &pid, Description: "item", Quantity: 1, UnitCost: 100, IgvAffectationType: "10"}},
		TaxConfig: tax.Config{TaxRate: 18}}); err == nil {
		t.Fatal("una dirección de otro proveedor debía rechazarse")
	}
}
