package database

import "time"

// SaasTenantProfile ficha comercial de una empresa (solo BD central): los datos de gestión que
// antes se llevaban en el Excel de activaciones. Las fechas van como "AAAA-MM-DD" (son días
// calendario, sin zona horaria) y ordenan bien como texto.
type SaasTenantProfile struct {
	TenantID     uint   `gorm:"primaryKey;autoIncrement:false" json:"tenant_id"`
	Seller       string `gorm:"size:80;index" json:"seller"`
	Channel      string `gorm:"size:40;index" json:"channel"`
	ContactName  string `gorm:"size:120" json:"contact_name"`
	ContactPhone string `gorm:"size:30" json:"contact_phone"`
	// StartDate inicio real del cliente; tenants.created_at es la fecha de alta en este sistema.
	StartDate string `gorm:"size:10" json:"start_date"`
	// EntryType cómo entró: "" | paid | free_1 | free_3 | free_6
	EntryType   string `gorm:"size:20" json:"entry_type"`
	ChurnDate   string `gorm:"size:10" json:"churn_date"`
	ChurnReason string `gorm:"size:255" json:"churn_reason"`
	// Datos tributarios anotados a mano (no cambian la configuración de la empresa).
	TaxRegime   string `gorm:"size:20" json:"tax_regime"`  // "" | nrus | rer | mype | general
	Certificate string `gorm:"size:20" json:"certificate"` // "" | demo | sunat | pse
	JungleZone  bool   `gorm:"not null;default:false" json:"jungle_zone"`
	// Alta de la empresa (lo que antes se marcaba en el Excel de activaciones).
	FormReceived    bool   `gorm:"not null;default:false" json:"form_received"`
	DepositReceived bool   `gorm:"not null;default:false" json:"deposit_received"`
	WhatsappGroup   bool   `gorm:"not null;default:false" json:"whatsapp_group"`
	PrinterDelivered bool  `gorm:"not null;default:false" json:"printer_delivered"`
	PrinterModel    string `gorm:"size:80" json:"printer_model"`
	// TrainingStatus capacitación: "" (pendiente) | scheduled | done | no_show
	TrainingStatus string `gorm:"size:20;index" json:"training_status"`
	// TrainingAt "AAAA-MM-DDTHH:MM", hora de Lima.
	TrainingAt    string    `gorm:"size:16" json:"training_at"`
	Trainer       string    `gorm:"size:80" json:"trainer"`
	RecordingSent bool      `gorm:"not null;default:false" json:"recording_sent"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (SaasTenantProfile) TableName() string { return "saas_tenant_profiles" }

// SaasTenantNote bitácora de seguimiento de una empresa. Es un historial: no se edita.
type SaasTenantNote struct {
	ID       uint   `gorm:"primaryKey" json:"id"`
	TenantID uint   `gorm:"not null;index" json:"tenant_id"`
	Note     string `gorm:"type:text;not null" json:"note"`
	// NextContact próximo contacto pactado ("AAAA-MM-DD"), opcional.
	NextContact string `gorm:"size:10" json:"next_contact"`
	// NoticeFor, si la nota es un aviso de vencimiento: el vencimiento avisado ("AAAA-MM-DD").
	// Al renovar cambia el vencimiento y la empresa vuelve a figurar como no avisada.
	NoticeFor   string    `gorm:"size:10" json:"notice_for"`
	AuthorID    uint      `json:"author_id"`
	AuthorEmail string    `gorm:"size:255" json:"author_email"`
	CreatedAt   time.Time `json:"created_at"`
}

func (SaasTenantNote) TableName() string { return "saas_tenant_notes" }
