package tenantmigrations

import (
	"fmt"

	"tukifac/pkg/database"

	"gorm.io/gorm"
)

// V202ContactAddresses crea tenant_contact_addresses (varias direcciones por cliente/proveedor, una principal) y deja a cada
// contacto que ya tenía dirección o ubigeo con UNA dirección principal copiada de ellos.
//
// Solo CREA una tabla nueva: no toca tenant_contacts ni ninguna tabla existente (las columnas address/ubigeo/country siguen
// siendo el espejo de la principal y todo lo que las lee sigue igual). El backfill es un único INSERT … SELECT por contacto sin
// filas todavía, por eso es repetible: correrlo de nuevo no duplica ni pisa direcciones ya editadas. Incluye los contactos
// borrados (los documentos viejos siguen apuntándoles). Usa solo SQL estándar (CURRENT_TIMESTAMP, COALESCE, TRIM): igual en
// MySQL estricto, MariaDB y SQLite.
type V202ContactAddresses struct{}

func (V202ContactAddresses) Version() int { return 202 }
func (V202ContactAddresses) Name() string { return "contact_addresses" }

func (V202ContactAddresses) Up(db *gorm.DB) error {
	if err := db.AutoMigrate(&database.TenantContactAddress{}); err != nil {
		return fmt.Errorf("crear tenant_contact_addresses: %w", err)
	}
	if !db.Migrator().HasTable("tenant_contacts") {
		return nil
	}
	err := db.Exec(`
		INSERT INTO tenant_contact_addresses
			(contact_id, label, address, ubigeo, country, is_primary, primary_flag, created_at, updated_at)
		SELECT c.id, ?, COALESCE(TRIM(c.address), ''), COALESCE(TRIM(c.ubigeo), ''), COALESCE(TRIM(c.country), ''),
		       1, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP
		FROM tenant_contacts c
		WHERE (COALESCE(TRIM(c.address), '') <> '' OR COALESCE(TRIM(c.ubigeo), '') <> '')
		  AND NOT EXISTS (SELECT 1 FROM tenant_contact_addresses a WHERE a.contact_id = c.id)`,
		database.ContactPrimaryLabel).Error
	if err != nil {
		return fmt.Errorf("backfill de direcciones principales: %w", err)
	}
	return nil
}
