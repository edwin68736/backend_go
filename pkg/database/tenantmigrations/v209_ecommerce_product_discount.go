package tenantmigrations

import (
	"fmt"
	"time"

	"gorm.io/gorm"
)

type v209ProductDiscount struct {
	ID        uint    `gorm:"primaryKey"`
	ProductID uint    `gorm:"not null;uniqueIndex"`
	Mode      string  `gorm:"size:10;not null"`
	Value     float64 `gorm:"type:decimal(15,2);not null"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (v209ProductDiscount) TableName() string { return "tenant_ecommerce_product_discounts" }

// V209EcommerceProductDiscount crea tenant_ecommerce_product_discounts: descuento por producto que solo
// aplica en la tienda virtual (porcentaje o monto fijo). No toca tenant_products. Idempotente.
type V209EcommerceProductDiscount struct{}

func (V209EcommerceProductDiscount) Version() int { return 209 }
func (V209EcommerceProductDiscount) Name() string { return "ecommerce_product_discount" }

func (V209EcommerceProductDiscount) Up(db *gorm.DB) error {
	mig := db.Migrator()
	if mig.HasTable(&v209ProductDiscount{}) {
		return nil
	}
	if err := mig.CreateTable(&v209ProductDiscount{}); err != nil {
		return fmt.Errorf("create tenant_ecommerce_product_discounts: %w", err)
	}
	return nil
}
