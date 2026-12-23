package database

import "time"

// Destinatarios de un aviso global (tabla central announcements).
const (
	AnnouncementProductAll      = "all"
	AnnouncementProductTukifac  = "tukifac"
	AnnouncementProductTukichef = "tukichef"
)

// Announcement es un aviso global (felicitaciones, comunicados) que la central muestra en un modal a los
// usuarios de todos los tenants al iniciar sesión, mientras esté activo y dentro de su vigencia.
//   - BodyHTML ya viene sanitizado (lista blanca); BodyRaw es lo que escribió el administrador.
//   - Revision sube al cambiar título o contenido: los clientes recuerdan "visto" por (id, revision), así que
//     editar el mensaje lo vuelve a mostrar; cambiar solo vigencia/destinatario/activo no.
type Announcement struct {
	ID        uint       `gorm:"primaryKey" json:"id"`
	Title     string     `gorm:"size:150;not null" json:"title"`
	BodyRaw   string     `gorm:"type:mediumtext" json:"body_raw"`
	BodyHTML  string     `gorm:"type:mediumtext" json:"body_html"`
	Active    bool       `gorm:"not null;default:false;index" json:"active"`
	StartsAt  *time.Time `json:"starts_at"`
	EndsAt    *time.Time `json:"ends_at"`
	Product   string     `gorm:"size:20;not null;default:all" json:"product"` // all | tukifac | tukichef
	Revision  int        `gorm:"not null;default:1" json:"revision"`
	CreatedBy uint       `json:"created_by"`
	UpdatedBy uint       `json:"updated_by"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

func (Announcement) TableName() string { return "announcements" }
