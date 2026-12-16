package tenantmigrations

import (
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// Agrega solo la columna, deja las ventas existentes detalladas (sin etiqueta) y es idempotente.
func TestV211SalePrintConsumption_AddsColumnWithoutTouchingRows(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE tenant_sales (id INTEGER PRIMARY KEY AUTOINCREMENT, number TEXT)`,
		`INSERT INTO tenant_sales (number) VALUES ('B001-1')`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := (V211SalePrintConsumption{}).Up(db); err != nil {
			t.Fatalf("pasada %d: %v", i, err)
		}
	}
	if !db.Migrator().HasColumn("tenant_sales", "print_consumption_label") {
		t.Fatal("falta tenant_sales.print_consumption_label")
	}
	var label *string
	db.Raw("SELECT print_consumption_label FROM tenant_sales WHERE id = 1").Row().Scan(&label)
	if label != nil && *label != "" {
		t.Errorf("la venta existente debe quedar detallada, got %q", *label)
	}
}
