package tenantmigrations

import (
	"fmt"

	"tukifac/pkg/database"

	"gorm.io/gorm"
)

// V207ContactCreditPolicy agrega la política de crédito por cliente a tenant_contacts: credit_limit (S/, 0 = sin límite),
// credit_days y credit_block_overdue. Todos con default, así que los clientes existentes quedan SIN restricción.
type V207ContactCreditPolicy struct{}

func (V207ContactCreditPolicy) Version() int { return 207 }
func (V207ContactCreditPolicy) Name() string { return "contact_credit_policy" }

func (V207ContactCreditPolicy) Up(db *gorm.DB) error {
	for _, col := range []string{"CreditLimit", "CreditDays", "CreditBlockOverdue"} {
		if db.Migrator().HasColumn(&database.TenantContact{}, col) {
			continue
		}
		if err := db.Migrator().AddColumn(&database.TenantContact{}, col); err != nil {
			return fmt.Errorf("agregar tenant_contacts.%s: %w", col, err)
		}
	}
	return nil
}
