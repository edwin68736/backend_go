package service

import (
	"strings"
	"testing"

	"tukifac/pkg/database"
)

func boolp(b bool) *bool    { return &b }
func strp(s string) *string { return &s }

func TestPublicNotice(t *testing.T) {
	if PublicNotice(nil) != "" {
		t.Fatal("nil → vacío")
	}
	off := &database.TenantEcommerceSettings{NoticeEnabled: false, NoticeMessage: "hola"}
	if PublicNotice(off) != "" {
		t.Fatal("aviso desactivado no debe exponer el mensaje")
	}
	on := &database.TenantEcommerceSettings{NoticeEnabled: true, NoticeMessage: "  Hoy cerramos temprano  "}
	if got := PublicNotice(on); got != "Hoy cerramos temprano" {
		t.Fatalf("got %q", got)
	}
	if PublicNotice(&database.TenantEcommerceSettings{NoticeEnabled: true, NoticeMessage: "   "}) != "" {
		t.Fatal("activo sin texto no muestra modal")
	}
}

func TestUpdateSettings_Notice(t *testing.T) {
	db := setupOrderOptionsDB(t)
	if err := db.AutoMigrate(&database.TenantEcommerceSettings{}); err != nil {
		t.Fatal(err)
	}
	svc := NewEcommerceService(db)

	// Activar sin mensaje → error.
	if _, err := svc.UpdateSettings(UpdateSettingsInput{NoticeEnabled: boolp(true)}); err == nil {
		t.Fatal("activar sin mensaje debe fallar")
	}
	// Activar con mensaje.
	s, err := svc.UpdateSettings(UpdateSettingsInput{NoticeEnabled: boolp(true), NoticeMessage: strp(" No atendemos pedidos hoy ")})
	if err != nil || !s.NoticeEnabled || s.NoticeMessage != "No atendemos pedidos hoy" {
		t.Fatalf("got %+v err=%v", s, err)
	}
	// Guardar otro campo no pisa el aviso.
	s, _ = svc.UpdateSettings(UpdateSettingsInput{Tagline: strp("x")})
	if !s.NoticeEnabled || s.NoticeMessage == "" {
		t.Fatal("el aviso no debe cambiar al editar otros campos")
	}
	// Desactivar conserva el texto pero ya no se publica.
	s, _ = svc.UpdateSettings(UpdateSettingsInput{NoticeEnabled: boolp(false)})
	if PublicNotice(s) != "" || s.NoticeMessage == "" {
		t.Fatalf("desactivado: %+v", s)
	}
	// Largo máximo.
	if _, err := svc.UpdateSettings(UpdateSettingsInput{NoticeMessage: strp(strings.Repeat("a", MaxNoticeMessageLen+1))}); err == nil {
		t.Fatal("mensaje demasiado largo debe fallar")
	}
	// Vaciar el mensaje con el aviso activo debe fallar.
	svc.UpdateSettings(UpdateSettingsInput{NoticeEnabled: boolp(true)})
	if _, err := svc.UpdateSettings(UpdateSettingsInput{NoticeEnabled: boolp(true), NoticeMessage: strp("  ")}); err == nil {
		t.Fatal("activo con mensaje vacío debe fallar")
	}
}
