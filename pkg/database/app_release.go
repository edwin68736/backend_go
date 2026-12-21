package database

import "time"

// Estados de una versión publicada de una app (tabla central app_releases).
const (
	AppReleaseDraft     = "draft"
	AppReleasePublished = "published"
	AppReleaseWithdrawn = "withdrawn"
)

// AppRelease es una versión de Tukifac/Tukichef que la central ofrece a los clientes.
//   - platform "windows": lleva instalador (.exe) + firma del updater de Tauri (contenido del .sig).
//   - platform "android": no lleva archivo; solo versión, versionCode y enlace a Play Store.
//
// Mandatory solo AVISA: la app muestra el aviso y el usuario decide si continúa.
type AppRelease struct {
	ID               uint       `gorm:"primaryKey" json:"id"`
	Product          string     `gorm:"size:20;not null;uniqueIndex:ux_app_release_ver,priority:1" json:"product"`  // tukifac | tukichef
	Platform         string     `gorm:"size:20;not null;uniqueIndex:ux_app_release_ver,priority:2" json:"platform"` // windows | android
	Version          string     `gorm:"size:30;not null;uniqueIndex:ux_app_release_ver,priority:3" json:"version"`  // x.y.z
	VersionCode      int        `gorm:"not null;default:0" json:"version_code"`                                     // Android
	Notes            string     `gorm:"type:text" json:"notes"`
	Status           string     `gorm:"size:12;not null;default:draft;index" json:"status"`
	Mandatory        bool       `gorm:"not null;default:false" json:"mandatory"`
	FileName         string     `gorm:"size:200" json:"file_name"`
	FilePath         string     `gorm:"size:400" json:"-"` // relativo a la carpeta de releases; nunca se expone
	FileSize         int64      `gorm:"not null;default:0" json:"file_size"`
	SHA256           string     `gorm:"size:64" json:"sha256"`
	UpdaterSignature string     `gorm:"type:text" json:"-"` // contenido del .sig (se entrega solo en el manifiesto)
	HasSignature     bool       `gorm:"-" json:"has_signature"`
	StoreURL         string     `gorm:"size:400" json:"store_url"`
	PublishedAt      *time.Time `json:"published_at"`
	CreatedBy        uint       `json:"created_by"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

func (AppRelease) TableName() string { return "app_releases" }
