package database

import "time"

// Estados de un prospecto.
const (
	ProspectPending = "pending"
	// ProspectActivating marca que se está creando su empresa (evita activarlo dos veces).
	ProspectActivating = "activating"
	ProspectActivated  = "activated"
	ProspectDiscarded  = "discarded"
)

// SaasProspect posible cliente captado en «Altas», antes de tener sistema (solo BD central).
// Vive fuera de tenants a propósito: no cuenta como empresa en listados, cobros ni reportes.
// Al activarse queda congelado como historial de cómo se captó al cliente; lo que realmente
// se contrató está en la empresa (TenantID) y su suscripción.
type SaasProspect struct {
	ID uint `gorm:"primaryKey" json:"id"`
	// RegisteredOn "AAAA-MM-DD".
	RegisteredOn string `gorm:"size:10;index" json:"registered_on"`
	SellerName   string `gorm:"size:80;index" json:"seller_name"`
	BusinessName string `gorm:"size:255;not null" json:"business_name"`
	// Document RUC o DNI, opcional.
	Document string `gorm:"size:20;index" json:"document"`
	Phone    string `gorm:"size:30;index" json:"phone"`
	Rubro    string `gorm:"size:30" json:"rubro"` // general | gastronomico
	PlanID   uint   `gorm:"not null;default:0" json:"plan_id"`
	// PlanName nombre del plan al momento de anotarlo (el catálogo puede cambiar).
	PlanName string `gorm:"size:100" json:"plan_name"`
	// Months ciclo ofrecido (1, 3, 6, 12); 0 = sin definir.
	Months int    `gorm:"not null;default:0" json:"months"`
	Notes  string `gorm:"size:1000" json:"notes"`
	// PaymentStatus conformidad de pago (solo estado, no registra cobros): pending | received | deposit | free.
	PaymentStatus string `gorm:"size:20" json:"payment_status"`
	// DepositAmount dato informativo cuando PaymentStatus = deposit.
	DepositAmount float64 `gorm:"not null;default:0" json:"deposit_amount"`
	FormStatus    string  `gorm:"size:20" json:"form_status"` // pending | received | no_response
	Status        string  `gorm:"size:20;index" json:"status"`
	DiscardReason string  `gorm:"size:255" json:"discard_reason"`

	TenantID    *uint      `gorm:"index" json:"tenant_id"`
	ActivatedAt *time.Time `json:"activated_at"`
	ActivatedBy string     `gorm:"size:255" json:"activated_by"`

	CreatedByID uint      `gorm:"not null;default:0" json:"created_by_id"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (SaasProspect) TableName() string { return "saas_prospects" }
