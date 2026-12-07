package tenantmigrations

import (
	"fmt"

	"tukifac/pkg/database"

	"gorm.io/gorm"
)

// V205BankMovementPaymentMethod agrega tenant_bank_movements.payment_method (método elegido en un ingreso/egreso manual). Solo
// agrega la columna: las filas anteriores quedan vacías y se siguen mostrando según la cuenta.
type V205BankMovementPaymentMethod struct{}

func (V205BankMovementPaymentMethod) Version() int { return 205 }
func (V205BankMovementPaymentMethod) Name() string { return "bank_movement_payment_method" }

func (V205BankMovementPaymentMethod) Up(db *gorm.DB) error {
	if db.Migrator().HasColumn(&database.TenantBankMovement{}, "PaymentMethod") {
		return nil
	}
	if err := db.Migrator().AddColumn(&database.TenantBankMovement{}, "PaymentMethod"); err != nil {
		return fmt.Errorf("agregar tenant_bank_movements.payment_method: %w", err)
	}
	return nil
}
