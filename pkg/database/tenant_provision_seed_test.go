package database

import (
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func newSeriesSeedTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&TenantDocumentSeries{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// Un tenant nuevo debe quedar listo para cotizar: la migración que siembra la serie de
// cotización corre antes de que exista la sucursal, así que el seed es el único responsable.
func TestSeedDocumentSeries_includesQuotationSeries(t *testing.T) {
	db := newSeriesSeedTestDB(t)
	if err := seedDocumentSeries(db, 1); err != nil {
		t.Fatalf("seedDocumentSeries: %v", err)
	}

	var row TenantDocumentSeries
	if err := db.Where("category = ?", "cotizacion").First(&row).Error; err != nil {
		t.Fatalf("falta la serie de cotización: %v", err)
	}
	if row.Series != "COT01" {
		t.Fatalf("series = %q want COT01", row.Series)
	}
	if row.SunatCode != "QT" {
		t.Fatalf("sunat_code = %q want QT", row.SunatCode)
	}
	if row.Correlative != 1 {
		t.Fatalf("correlative = %d want 1", row.Correlative)
	}
	if !row.Active {
		t.Fatal("la serie de cotización debe quedar activa")
	}
}

// Cada categoría emitible debe quedar cubierta al provisionar el tenant.
func TestSeedDocumentSeries_coversEveryCategory(t *testing.T) {
	db := newSeriesSeedTestDB(t)
	if err := seedDocumentSeries(db, 1); err != nil {
		t.Fatalf("seedDocumentSeries: %v", err)
	}

	for _, category := range []string{
		"venta", "cotizacion", "nota_credito", "nota_debito",
		"guia_remision", "guia_transportista", "retencion", "percepcion",
	} {
		var count int64
		db.Model(&TenantDocumentSeries{}).Where("category = ?", category).Count(&count)
		if count == 0 {
			t.Errorf("categoría %q sin serie sembrada", category)
		}
	}
}

// El seed no debe duplicar series si el tenant ya las tiene.
func TestSeedDocumentSeries_skipsWhenSeriesExist(t *testing.T) {
	db := newSeriesSeedTestDB(t)
	if err := db.Create(&TenantDocumentSeries{
		BranchID: 1, DocType: "BOLETA", SunatCode: "03", Category: "venta",
		Series: "B001", Correlative: 5, Active: true,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := seedDocumentSeries(db, 1); err != nil {
		t.Fatalf("seedDocumentSeries: %v", err)
	}

	var total int64
	db.Model(&TenantDocumentSeries{}).Count(&total)
	if total != 1 {
		t.Fatalf("total series = %d want 1 (no debe re-sembrar)", total)
	}
}

func newRolesSeedTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&TenantRole{}, &TenantUser{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// Regresión (alta de empresas 21-22 dic 2026): desde V215 las migraciones ya crean, en la BD vacía, los roles
// de sistema de Tukichef ANTES del seed. El seed contaba todos los roles, creía que ya estaba sembrado y no
// creaba «Administrador», con lo que seedAdminUser fallaba («rol Administrador: record not found») y la empresa
// quedaba sin BD. Con roles de Tukichef ya presentes, el seed del ERP debe crear igual sus 6 roles.
func TestSeedTenantRoles_createsERPRolesEvenWhenTukichefRolesExist(t *testing.T) {
	db := newRolesSeedTestDB(t)
	if err := db.Create(&[]TenantRole{
		{Name: "Admin restaurante", IsSystem: true, Product: ProductTukichef},
		{Name: "Mozo", IsSystem: true, Product: ProductTukichef},
	}).Error; err != nil {
		t.Fatal(err)
	}

	if err := seedTenantRoles(db); err != nil {
		t.Fatalf("seedTenantRoles: %v", err)
	}

	var erp int64
	db.Model(&TenantRole{}).Where("product = ?", ProductTukifac).Count(&erp)
	if erp != 6 {
		t.Fatalf("roles del ERP = %d, want 6", erp)
	}
	var admin TenantRole
	if err := db.Where("name = ? AND product = ?", "Administrador", ProductTukifac).First(&admin).Error; err != nil {
		t.Fatalf("falta el rol Administrador del ERP: %v", err)
	}

	// Idempotente: una segunda pasada no duplica.
	if err := seedTenantRoles(db); err != nil {
		t.Fatal(err)
	}
	db.Model(&TenantRole{}).Where("product = ?", ProductTukifac).Count(&erp)
	if erp != 6 {
		t.Fatalf("tras segunda pasada roles del ERP = %d, want 6", erp)
	}
}

// seedAdminUser debe tomar el «Administrador» del ERP, no un rol homónimo de otro producto.
func TestSeedAdminUser_usesERPAdministrador(t *testing.T) {
	db := newRolesSeedTestDB(t)
	if err := db.Create(&TenantRole{Name: "Administrador", IsSystem: true, Product: ProductTukichef}).Error; err != nil {
		t.Fatal(err)
	}
	if err := seedTenantRoles(db); err != nil {
		t.Fatal(err)
	}
	if err := seedAdminUser(db, TenantSeedInput{AdminEmail: "a@x.test", AdminPassword: "Prueba#12345"}, 1); err != nil {
		t.Fatalf("seedAdminUser: %v", err)
	}
	var u TenantUser
	if err := db.Where("email = ?", "a@x.test").First(&u).Error; err != nil {
		t.Fatal(err)
	}
	var r TenantRole
	if err := db.First(&r, u.RoleID).Error; err != nil {
		t.Fatal(err)
	}
	if r.Product != ProductTukifac {
		t.Fatalf("el admin quedó con un rol de product=%q, want %q", r.Product, ProductTukifac)
	}
}
