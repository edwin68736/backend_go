package tenantmigrations

import (
	"fmt"

	"tukifac/pkg/database"

	"gorm.io/gorm"
)

// V203SaleClientAddresses crea tenant_sale_client_addresses: la dirección del cliente congelada por venta (ver
// database.TenantSaleClientAddress). Solo CREA una tabla nueva; no toca ninguna existente ni rellena ventas antiguas (esas
// siguen leyendo el contacto como siempre).
type V203SaleClientAddresses struct{}

func (V203SaleClientAddresses) Version() int { return 203 }
func (V203SaleClientAddresses) Name() string { return "sale_client_addresses" }

func (V203SaleClientAddresses) Up(db *gorm.DB) error {
	if err := db.AutoMigrate(&database.TenantSaleClientAddress{}); err != nil {
		return fmt.Errorf("crear tenant_sale_client_addresses: %w", err)
	}
	return nil
}
