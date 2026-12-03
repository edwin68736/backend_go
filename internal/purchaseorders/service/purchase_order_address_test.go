package service

import (
	"testing"

	"tukifac/pkg/database"
)

// F5: la orden de compra congela la dirección del proveedor elegida; editar o borrar la dirección después no la cambia; al
// editar la orden solo se vuelve a congelar si cambia el proveedor o se elige otra dirección; un id ajeno se rechaza.
func TestPurchaseOrder_DireccionDelProveedorCongelada(t *testing.T) {
	f := newFixture(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(f.db.AutoMigrate(&database.TenantContactAddress{}, &database.TenantDocumentAddress{}))
	must(database.SetContactPrimaryAddress(f.db, f.supplier, "Av. Principal 1", "150101", ""))
	second := database.TenantContactAddress{ContactID: f.supplier, Label: "Almacén", Address: "Jr. Almacén 2", Ubigeo: "150101"}
	must(f.db.Create(&second).Error)
	third := database.TenantContactAddress{ContactID: f.supplier, Label: "Oficina", Address: "Av. Oficina 3", Ubigeo: "150101"}
	must(f.db.Create(&third).Error)
	kind := database.DocAddressPurchaseOrder

	// Dirección de otro proveedor: se rechaza.
	other := database.TenantContact{Type: "supplier", DocType: "RUC", DocNumber: "20131312955", BusinessName: "Otro"}
	must(f.db.Create(&other).Error)
	must(database.SetContactPrimaryAddress(f.db, other.ID, "Jr. Ajena 9", "150101", ""))
	var foreign database.TenantContactAddress
	must(f.db.Where("contact_id = ?", other.ID).First(&foreign).Error)
	bad := f.input()
	bad.ContactAddressID = &foreign.ID
	if _, err := f.svc.Create(bad); err == nil {
		t.Fatal("una dirección de otro proveedor debía rechazarse")
	}

	in := f.input()
	in.ContactAddressID = &second.ID
	po, err := f.svc.Create(in)
	must(err)
	if row := database.LoadDocumentAddress(f.db, kind, po.ID, f.supplier); row == nil || row.Address != "Jr. Almacén 2" {
		t.Fatalf("dirección congelada: %+v", row)
	}

	// Editar y borrar la dirección del proveedor no cambia la orden.
	must(f.db.Model(&database.TenantContactAddress{}).Where("id = ?", second.ID).Update("address", "Jr. Cambiada 77").Error)
	must(f.db.Delete(&database.TenantContactAddress{}, second.ID).Error)
	if row := database.LoadDocumentAddress(f.db, kind, po.ID, f.supplier); row == nil || row.Address != "Jr. Almacén 2" {
		t.Fatalf("tras editar/borrar: %+v", row)
	}

	// Editar la orden SIN elegir dirección y con el mismo proveedor: conserva la congelada.
	up := f.input()
	up.Notes = "cambio de notas"
	_, err = f.svc.Update(po.ID, up)
	must(err)
	if row := database.LoadDocumentAddress(f.db, kind, po.ID, f.supplier); row == nil || row.Address != "Jr. Almacén 2" {
		t.Fatalf("tras editar la orden sin elegir: %+v", row)
	}

	// Elegir otra dirección al editar: se reemplaza.
	up.ContactAddressID = &third.ID
	_, err = f.svc.Update(po.ID, up)
	must(err)
	if row := database.LoadDocumentAddress(f.db, kind, po.ID, f.supplier); row == nil || row.Address != "Av. Oficina 3" {
		t.Fatalf("tras elegir otra: %+v", row)
	}

	// Sin elegir (API vieja) en una orden nueva: la principal.
	po2, err := f.svc.Create(f.input())
	must(err)
	if row := database.LoadDocumentAddress(f.db, kind, po2.ID, f.supplier); row == nil || row.Address != "Av. Principal 1" {
		t.Fatalf("orden sin dirección elegida: %+v", row)
	}
}
