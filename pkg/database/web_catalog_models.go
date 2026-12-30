package database

import "time"

// Catálogo web de la empresa (tukifac.com/productos), solo BD central.
//
// No duplica productos: cada ficha apunta a un producto o combo del módulo de equipos y guarda
// únicamente lo que es propio de la vitrina (fotos, descripción, categoría, precio publicado).

const (
	WebCatalogSourceProduct = "product" // equip_products
	WebCatalogSourceCombo   = "combo"   // equip_combos
)

type WebCatalogCategory struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	Name      string    `gorm:"size:100;not null;uniqueIndex" json:"name"`
	Sort      int       `gorm:"not null;default:0" json:"sort"`
	ImageURL  string    `gorm:"size:200" json:"image_url"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (WebCatalogCategory) TableName() string { return "web_catalog_categories" }

type WebCatalogItem struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	SourceKind  string    `gorm:"size:10;not null;uniqueIndex:ux_web_catalog_source,priority:1" json:"source_kind"`
	SourceID    uint      `gorm:"not null;uniqueIndex:ux_web_catalog_source,priority:2" json:"source_id"`
	Visible     bool      `gorm:"not null;default:false;index" json:"visible"`
	Featured    bool      `gorm:"not null;default:false" json:"featured"`
	Title       string    `gorm:"size:150" json:"title"` // vacío = nombre del producto de equipos
	Description string    `gorm:"type:text" json:"description"`
	Price       float64   `gorm:"type:decimal(15,2);not null;default:0" json:"price"`     // 0 = precio de referencia
	OldPrice    float64   `gorm:"type:decimal(15,2);not null;default:0" json:"old_price"` // «antes», opcional
	CategoryID  *uint     `gorm:"index" json:"category_id"`
	Sort        int       `gorm:"not null;default:0" json:"sort"`
	Images      []string  `gorm:"type:text;serializer:json" json:"images"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (WebCatalogItem) TableName() string { return "web_catalog_items" }

// WebCatalogSettings ajustes de la tienda pública (una sola fila, ID 1). Config es el JSON de
// webcatalog/service.StoreConfig: datos del negocio, diseño, banners y medios de pago.
type WebCatalogSettings struct {
	ID        uint      `gorm:"primaryKey" json:"-"`
	Config    string    `gorm:"type:text" json:"-"`
	UpdatedAt time.Time `json:"-"`
}

func (WebCatalogSettings) TableName() string { return "web_catalog_settings" }
