package service

import (
	"strings"
	"testing"
)

func TestNormalizeConsumptionLabel(t *testing.T) {
	if got := NormalizeConsumptionLabel("   "); got != "" {
		t.Errorf("vacío debe seguir vacío (detallado), got %q", got)
	}
	if got := NormalizeConsumptionLabel("  Consumo   del   menú "); got != "Consumo del menú" {
		t.Errorf("got %q", got)
	}
	long := strings.Repeat("ñ", 100)
	if got := NormalizeConsumptionLabel(long); len([]rune(got)) != MaxConsumptionLabelLen {
		t.Errorf("debe recortar a %d caracteres, got %d", MaxConsumptionLabelLen, len([]rune(got)))
	}
}
