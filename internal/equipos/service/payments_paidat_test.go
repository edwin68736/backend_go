package service

import (
	"testing"
	"time"
)

// Regresión (10-dic-2026, pedido 247): el front manda paid_at = "YYYY-MM-DD" (hoy).
// Antes se guardaba a las 12:00 de Lima y, si el cobro se registraba antes de las
// 11:00, el servidor lo rechazaba con «la fecha del cobro no puede ser futura».
func TestParsePaidAt_FechaDeHoyNuncaEsFutura(t *testing.T) {
	now := time.Now()
	today := now.In(limaLoc()).Format("2006-01-02")

	got, err := parsePaidAt(today)
	if err != nil {
		t.Fatalf("error inesperado: %v", err)
	}
	if got.After(now.Add(time.Hour)) {
		t.Fatalf("la fecha de hoy quedó en el futuro: %v (ahora %v)", got, now)
	}
}

func TestParsePaidAt_FechaFuturaSigueRechazable(t *testing.T) {
	tomorrow := time.Now().In(limaLoc()).AddDate(0, 0, 2).Format("2006-01-02")
	got, err := parsePaidAt(tomorrow)
	if err != nil {
		t.Fatalf("error inesperado: %v", err)
	}
	if !got.After(time.Now().Add(time.Hour)) {
		t.Fatalf("una fecha futura debe seguir cayendo en el futuro: %v", got)
	}
}

func TestParsePaidAt_FechaPasadaConservaMediodia(t *testing.T) {
	got, err := parsePaidAt("2026-12-04")
	if err != nil {
		t.Fatalf("error inesperado: %v", err)
	}
	if h := got.In(limaLoc()).Hour(); h != 12 {
		t.Fatalf("una fecha pasada debe guardarse a las 12:00 de Lima, no a las %d", h)
	}
}
