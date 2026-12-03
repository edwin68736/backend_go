package service

import (
	"fmt"
	"testing"

	"tukifac/pkg/database"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupContactImportAddrDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&database.TenantContact{}, &database.TenantContactAddress{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func primaryOf(t *testing.T, db *gorm.DB, doc string) (database.TenantContact, database.TenantContactAddress) {
	t.Helper()
	var c database.TenantContact
	if err := db.Where("doc_number = ?", doc).First(&c).Error; err != nil {
		t.Fatal(err)
	}
	var a database.TenantContactAddress
	if err := db.Where("contact_id = ? AND is_primary = ?", c.ID, true).First(&a).Error; err != nil {
		t.Fatalf("sin dirección principal: %v", err)
	}
	return c, a
}

// La importación trae UNA dirección: crea la principal con su país y, al reimportar sin país,
// conserva el que ya tenía; con país nuevo lo reemplaza. Las direcciones extra no se tocan.
func TestBulkImportContacts_PaisYDireccionPrincipal(t *testing.T) {
	db := setupContactImportAddrDB(t)
	svc := NewContactService(db)

	res, err := svc.BulkImportContacts([]BulkImportContactItem{
		{RowNumber: 2, DocType: "RUC", DocNumber: "20123456789", BusinessName: "Hotel SAC", Address: "Av. Sol 1", Ubigeo: "080101", Country: "us"},
	})
	if err != nil || res.Created != 1 {
		t.Fatalf("err=%v res=%+v", err, res)
	}
	c, a := primaryOf(t, db, "20123456789")
	if a.Country != "US" || c.Country != "US" || a.Address != "Av. Sol 1" {
		t.Fatalf("país/dirección mal guardados: contacto=%q fila=%+v", c.Country, a)
	}

	// Dirección extra agregada a mano: la importación no debe tocarla.
	extra := database.TenantContactAddress{ContactID: c.ID, Label: "Almacén", Address: "Jr. Extra 5"}
	if err := db.Create(&extra).Error; err != nil {
		t.Fatal(err)
	}

	// Reimporta sin país: conserva US.
	if _, err := svc.BulkImportContacts([]BulkImportContactItem{
		{RowNumber: 2, DocType: "RUC", DocNumber: "20123456789", BusinessName: "Hotel SAC", Address: "Av. Sol 2", Ubigeo: "080101"},
	}); err != nil {
		t.Fatal(err)
	}
	_, a = primaryOf(t, db, "20123456789")
	if a.Country != "US" || a.Address != "Av. Sol 2" {
		t.Fatalf("sin país debe conservar US y actualizar dirección: %+v", a)
	}
	var e database.TenantContactAddress
	db.First(&e, extra.ID)
	if e.Address != "Jr. Extra 5" || e.IsPrimary {
		t.Fatalf("la dirección extra no debe tocarse: %+v", e)
	}

	// Reimporta con otro país.
	if _, err := svc.BulkImportContacts([]BulkImportContactItem{
		{RowNumber: 2, DocType: "RUC", DocNumber: "20123456789", BusinessName: "Hotel SAC", Address: "Av. Sol 2", Ubigeo: "080101", Country: "PE"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, a = primaryOf(t, db, "20123456789"); a.Country != "PE" {
		t.Fatalf("país no actualizado: %+v", a)
	}
}

func TestBulkImportContacts_PaisInvalido(t *testing.T) {
	db := setupContactImportAddrDB(t)
	res, err := NewContactService(db).BulkImportContacts([]BulkImportContactItem{
		{RowNumber: 2, DocType: "RUC", DocNumber: "20123456789", BusinessName: "X", Country: "PERU"},
		{RowNumber: 3, DocType: "RUC", DocNumber: "20987654321", BusinessName: "Y", Country: "1A"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Created != 0 || len(res.Failed) != 2 {
		t.Fatalf("esperaba 2 rechazadas, got %+v", res)
	}
}
