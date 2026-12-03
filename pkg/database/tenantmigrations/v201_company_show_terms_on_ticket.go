package tenantmigrations

import (
	"fmt"

	"gorm.io/gorm"
)

type v201CompanyConfig struct {
	ShowTermsOnTicket bool `gorm:"column:show_terms_on_ticket;default:false"`
}

func (v201CompanyConfig) TableName() string { return "tenant_company_configs" }

// V201CompanyShowTermsOnTicket ajuste global del tenant: imprimir también los términos y
// condiciones en el comprobante formato ticket (PDF y ESC/POS). Apagado por defecto; el A4 no
// depende de él.
type V201CompanyShowTermsOnTicket struct{}

func (V201CompanyShowTermsOnTicket) Version() int { return 201 }
func (V201CompanyShowTermsOnTicket) Name() string { return "company_show_terms_on_ticket" }

func (V201CompanyShowTermsOnTicket) Up(db *gorm.DB) error {
	mig := db.Migrator()
	st := &v201CompanyConfig{}
	if !mig.HasColumn(st, "ShowTermsOnTicket") {
		if err := mig.AddColumn(st, "ShowTermsOnTicket"); err != nil {
			return fmt.Errorf("add tenant_company_configs.show_terms_on_ticket: %w", err)
		}
	}
	return nil
}
