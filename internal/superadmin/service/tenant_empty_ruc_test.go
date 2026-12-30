package service

import (
	"testing"

	"tukifac/pkg/database"
)

// El índice único del RUC admite varios NULL pero un solo '': dos empresas sin RUC deben poder existir.
func TestUpdateSinRucGuardaNulo(t *testing.T) {
	s := setupTenantListDB(t)
	for _, id := range []uint{1, 2} {
		if err := s.Update(id, database.Tenant{Name: "Sin RUC", Status: "active"}); err != nil {
			t.Fatalf("empresa %d: %v", id, err)
		}
	}
	var nulls int64
	s.db.Model(&database.Tenant{}).Where("ruc IS NULL").Count(&nulls)
	if nulls != 2 {
		t.Fatalf("se esperaban 2 RUC nulos, hay %d", nulls)
	}
}
