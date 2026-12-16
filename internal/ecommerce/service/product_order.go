package service

import (
	"fmt"

	"tukifac/pkg/database"

	"gorm.io/gorm/clause"
)

// MaxStoreOrder tope del número de orden (evita valores absurdos).
const MaxStoreOrder = 99999

func (s *EcommerceService) storeOrdersByProduct(ids []uint) map[uint]int {
	out := map[uint]int{}
	if len(ids) == 0 {
		return out
	}
	var rows []database.TenantEcommerceProductOrder
	if err := s.db.Where("product_id IN ?", ids).Find(&rows).Error; err != nil {
		return out
	}
	for _, r := range rows {
		out[r.ProductID] = r.SortOrder
	}
	return out
}

// SetStoreOrder fija (o quita, con nil) el número de orden de un producto en la tienda virtual.
// Solo afecta el orden de la tienda; no toca el producto. Los empates se resuelven por el orden
// de catálogo de siempre.
func (s *EcommerceService) SetStoreOrder(productID uint, order *int) error {
	var n int64
	if err := s.db.Model(&database.TenantProduct{}).Where("id = ?", productID).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("producto no encontrado")
	}
	if order == nil {
		return s.db.Where("product_id = ?", productID).Delete(&database.TenantEcommerceProductOrder{}).Error
	}
	if *order < 1 || *order > MaxStoreOrder {
		return fmt.Errorf("el orden debe ser un número entre 1 y %d", MaxStoreOrder)
	}
	row := database.TenantEcommerceProductOrder{ProductID: productID, SortOrder: *order}
	return s.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "product_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"sort_order", "updated_at"}),
	}).Create(&row).Error
}

// storeSortBy orden de la tienda: por número de orden si la tabla existe (V210); si el tenant aún
// no la tiene, el orden de catálogo de siempre — la tienda nunca se cae por una migración pendiente.
func (s *EcommerceService) storeSortBy() string {
	if s.db.Migrator().HasTable(&database.TenantEcommerceProductOrder{}) {
		return "store_order"
	}
	return "catalog"
}
