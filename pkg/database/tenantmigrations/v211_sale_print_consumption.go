package tenantmigrations

import (
	"fmt"

	"gorm.io/gorm"
)

type v211Sale struct {
	PrintConsumptionLabel string `gorm:"column:print_consumption_label;size:60"`
}

func (v211Sale) TableName() string { return "tenant_sales" }

// V211SalePrintConsumption agrega tenant_sales.print_consumption_label: texto de la venta «por consumo» de Tukichef (vacío =
// comprobante detallado). Solo agrega una columna nullable; las ventas existentes no se tocan. Idempotente.
type V211SalePrintConsumption struct{}

func (V211SalePrintConsumption) Version() int { return 211 }
func (V211SalePrintConsumption) Name() string { return "sale_print_consumption" }

func (V211SalePrintConsumption) Up(db *gorm.DB) error {
	mig := db.Migrator()
	if sale := &(v211Sale{}); !mig.HasColumn(sale, "PrintConsumptionLabel") {
		if err := mig.AddColumn(sale, "PrintConsumptionLabel"); err != nil {
			return fmt.Errorf("add tenant_sales.print_consumption_label: %w", err)
		}
	}
	return nil
}
