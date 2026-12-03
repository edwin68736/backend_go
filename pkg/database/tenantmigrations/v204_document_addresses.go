package tenantmigrations

import (
	"fmt"

	"tukifac/pkg/database"

	"gorm.io/gorm"
)

// V204DocumentAddresses crea tenant_document_addresses: la dirección del proveedor congelada por compra u orden de compra (ver
// database.TenantDocumentAddress). Solo CREA una tabla nueva; no toca ninguna existente ni rellena documentos antiguos.
type V204DocumentAddresses struct{}

func (V204DocumentAddresses) Version() int { return 204 }
func (V204DocumentAddresses) Name() string { return "document_addresses" }

func (V204DocumentAddresses) Up(db *gorm.DB) error {
	if err := db.AutoMigrate(&database.TenantDocumentAddress{}); err != nil {
		return fmt.Errorf("crear tenant_document_addresses: %w", err)
	}
	return nil
}
