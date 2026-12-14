package service

import (
	"fmt"
	"testing"

	"tukifac/pkg/database"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func syncTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&database.TenantSale{}, &database.TenantInvoice{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// Regresión: un reenvío de un comprobante ya aceptado/observado responde 1033; el webhook «rejected» no debe bajarlo a
// rechazado ni pisar su mensaje.
func TestApplyStatus_1033NoPisaObservado(t *testing.T) {
	db := syncTestDB(t)
	sale := database.TenantSale{Series: "B001", Number: "B001-00000005", DocType: "BOLETA", BillingStatus: "accepted"}
	if err := db.Create(&sale).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.TenantInvoice{SaleID: sale.ID, PipelineStatus: "OBSERVED", SunatMessage: "La Boleta ... aceptada", SunatCDRCode: "0"}).Error; err != nil {
		t.Fatal(err)
	}
	err := NewSyncService().ApplyStatus(db, &StatusWebhookPayload{
		SaleID: sale.ID, Status: "rejected", SunatCode: "1033",
		SunatMessage: "1033 - El comprobante fue registrado previamente con otros datos",
	})
	if err != nil {
		t.Fatal(err)
	}
	var inv database.TenantInvoice
	db.Where("sale_id = ?", sale.ID).First(&inv)
	if inv.PipelineStatus != "OBSERVED" || inv.SunatCDRCode != "0" || inv.SunatMessage != "La Boleta ... aceptada" {
		t.Fatalf("el estado confirmado se pisó: %+v", inv)
	}
	var s database.TenantSale
	db.First(&s, sale.ID)
	if s.BillingStatus != "accepted" {
		t.Fatalf("la venta pasó a %q", s.BillingStatus)
	}

	// Un rechazo real (otro código) sobre un pendiente sí se aplica.
	sale2 := database.TenantSale{Series: "B001", Number: "B001-00000009", DocType: "BOLETA", BillingStatus: "pending"}
	db.Create(&sale2)
	if err := NewSyncService().ApplyStatus(db, &StatusWebhookPayload{SaleID: sale2.ID, Status: "rejected", SunatCode: "2335", SunatMessage: "otro"}); err != nil {
		t.Fatal(err)
	}
	var s2 database.TenantSale
	db.First(&s2, sale2.ID)
	if s2.BillingStatus != "rejected" {
		t.Fatalf("un rechazo real debe aplicarse, quedó %q", s2.BillingStatus)
	}
}
