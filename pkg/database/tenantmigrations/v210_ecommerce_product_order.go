package tenantmigrations

import (
	"fmt"
	"time"

	"gorm.io/gorm"
)

type v210ProductOrder struct {
	ID        uint `gorm:"primaryKey"`
	ProductID uint `gorm:"not null;uniqueIndex"`
	SortOrder int  `gorm:"not null"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (v210ProductOrder) TableName() string { return "tenant_ecommerce_product_orders" }

// V210EcommerceProductOrder crea tenant_ecommerce_product_orders: número de orden de cada producto en
// la tienda virtual (solo afecta el orden de la tienda). Idempotente.
type V210EcommerceProductOrder struct{}

func (V210EcommerceProductOrder) Version() int { return 210 }
func (V210EcommerceProductOrder) Name() string { return "ecommerce_product_order" }

func (V210EcommerceProductOrder) Up(db *gorm.DB) error {
	mig := db.Migrator()
	if mig.HasTable(&v210ProductOrder{}) {
		return nil
	}
	if err := mig.CreateTable(&v210ProductOrder{}); err != nil {
		return fmt.Errorf("create tenant_ecommerce_product_orders: %w", err)
	}
	return nil
}
