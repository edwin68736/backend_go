package service

import (
	"fmt"
	"strings"

	productservice "tukifac/internal/products/service"
	"tukifac/pkg/database"

	"gorm.io/gorm/clause"
)

const (
	DiscountPercent = "percent"
	DiscountAmount  = "amount"
	// minDiscountedPrice piso del precio final: un descuento nunca deja un producto gratis.
	minDiscountedPrice = 0.01
)

// ApplyDiscount devuelve el precio final con el descuento de la tienda. Un modo desconocido o un
// valor inválido deja el precio intacto. Nunca baja de minDiscountedPrice ni sube el precio.
func ApplyDiscount(mode string, value, price float64) float64 {
	if price <= 0 || value <= 0 {
		return price
	}
	var final float64
	switch mode {
	case DiscountPercent:
		if value >= 100 {
			return price
		}
		final = price * (1 - value/100)
	case DiscountAmount:
		final = price - value
	default:
		return price
	}
	final = round2(final)
	if final < minDiscountedPrice {
		final = minDiscountedPrice
	}
	if final > price {
		return price
	}
	return final
}

func (s *EcommerceService) discountFor(productID uint) *database.TenantEcommerceProductDiscount {
	var d database.TenantEcommerceProductDiscount
	if err := s.db.Where("product_id = ?", productID).Limit(1).Find(&d).Error; err != nil || d.ID == 0 {
		return nil
	}
	return &d
}

func (s *EcommerceService) discountsByProduct(ids []uint) map[uint]database.TenantEcommerceProductDiscount {
	out := map[uint]database.TenantEcommerceProductDiscount{}
	if len(ids) == 0 {
		return out
	}
	var rows []database.TenantEcommerceProductDiscount
	if err := s.db.Where("product_id IN ?", ids).Find(&rows).Error; err != nil {
		return out
	}
	for _, r := range rows {
		out[r.ProductID] = r
	}
	return out
}

// PublicProductItem producto de la tienda: sale_price ya trae el descuento; original_price es el
// precio de lista (solo si hay descuento) para mostrarlo tachado.
type PublicProductItem struct {
	productservice.ProductReportItem
	OriginalPrice         *float64 `json:"original_price,omitempty"`
	DiscountMode          string   `json:"discount_mode,omitempty"`
	DiscountValue         float64  `json:"discount_value,omitempty"`
	OriginalMinPresentPrc *float64 `json:"original_min_presentation_price,omitempty"`
}

func (s *EcommerceService) withDiscounts(rows []productservice.ProductReportItem) []PublicProductItem {
	ids := make([]uint, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	discs := s.discountsByProduct(ids)
	out := make([]PublicProductItem, 0, len(rows))
	for _, r := range rows {
		it := PublicProductItem{ProductReportItem: r}
		if d, ok := discs[r.ID]; ok {
			if r.SalePrice > 0 {
				orig := r.SalePrice
				if final := ApplyDiscount(d.Mode, d.Value, orig); final < orig {
					it.OriginalPrice = &orig
					it.SalePrice = final
					it.DiscountMode, it.DiscountValue = d.Mode, d.Value
				}
			}
			if r.MinPresentationPrice != nil && *r.MinPresentationPrice > 0 {
				orig := *r.MinPresentationPrice
				if final := ApplyDiscount(d.Mode, d.Value, orig); final < orig {
					it.OriginalMinPresentPrc = &orig
					it.MinPresentationPrice = &final
					it.DiscountMode, it.DiscountValue = d.Mode, d.Value
				}
			}
		}
		out = append(out, it)
	}
	return out
}

// ── Administración (vista «Productos» de Tienda virtual) ─────────────

// AdminProductItem fila de la vista de administración.
type AdminProductItem struct {
	ID            uint     `json:"id"`
	Code          string   `json:"code"`
	Name          string   `json:"name"`
	ImageURL      string   `json:"image_url"`
	CategoryName  string   `json:"category_name"`
	SalePrice     float64  `json:"sale_price"`
	MinPrice      *float64 `json:"min_presentation_price,omitempty"`
	HasOptions    bool     `json:"has_options"` // presentaciones o unidades de venta: el monto fijo no se permite
	DiscountMode  string   `json:"discount_mode,omitempty"`
	DiscountValue float64  `json:"discount_value,omitempty"`
	FinalPrice    float64  `json:"final_price"`
	StoreOrder    *int     `json:"store_order"` // posición en la tienda; null = sin número
}

// ListAdminProducts productos activos publicados en la tienda (mismo filtro que la tienda pública).
func (s *EcommerceService) ListAdminProducts(query string, categoryID uint, page, perPage int) ([]AdminProductItem, int64, error) {
	if perPage <= 0 || perPage > 200 {
		perPage = 50
	}
	if page < 1 {
		page = 1
	}
	params := productservice.ProductListParams{
		Query: query, ActiveOnly: true, ShowInDigitalCatalogOnly: true, ExcludeCombos: true,
		SortBy: s.storeSortBy(), Limit: perPage, Offset: (page - 1) * perPage,
	}
	if categoryID > 0 {
		params.CategoryIDs = s.PublicCategoryIDsLike(categoryID)
	}
	rows, total, err := productservice.NewProductService(s.db).ListReport(params)
	if err != nil {
		return nil, 0, err
	}
	ids := make([]uint, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	discs := s.discountsByProduct(ids)
	orders := s.storeOrdersByProduct(ids)
	opts := s.productsWithOptions(ids)
	out := make([]AdminProductItem, 0, len(rows))
	for _, r := range rows {
		it := AdminProductItem{
			ID: r.ID, Code: r.Code, Name: r.Name, ImageURL: r.ImageURL, CategoryName: r.CategoryName,
			SalePrice: r.SalePrice, MinPrice: r.MinPresentationPrice, HasOptions: opts[r.ID], FinalPrice: r.SalePrice,
		}
		if o, ok := orders[r.ID]; ok {
			v := o
			it.StoreOrder = &v
		}
		if d, ok := discs[r.ID]; ok {
			it.DiscountMode, it.DiscountValue = d.Mode, d.Value
			base := r.SalePrice
			if base <= 0 && r.MinPresentationPrice != nil {
				base = *r.MinPresentationPrice
			}
			it.FinalPrice = ApplyDiscount(d.Mode, d.Value, base)
		}
		out = append(out, it)
	}
	return out, total, nil
}

// productsWithOptions marca los productos con presentaciones activas o unidades de venta activas.
func (s *EcommerceService) productsWithOptions(ids []uint) map[uint]bool {
	out := map[uint]bool{}
	if len(ids) == 0 {
		return out
	}
	var a, b []uint
	s.db.Model(&database.TenantProductSaleUnit{}).Where("product_id IN ? AND active = ?", ids, true).Distinct().Pluck("product_id", &a)
	s.db.Model(&database.TenantProductPresentation{}).Where("product_id IN ? AND active = ?", ids, true).Distinct().Pluck("product_id", &b)
	for _, id := range a {
		out[id] = true
	}
	for _, id := range b {
		out[id] = true
	}
	return out
}

// DiscountResult resumen de aplicar un descuento masivo.
type DiscountResult struct {
	Applied int      `json:"applied"`
	Skipped []string `json:"skipped"` // «Producto: motivo»
}

// SetDiscounts aplica el mismo descuento a varios productos de la tienda. Reglas v1:
//   - porcentaje: > 0 y < 100, vale para todos (base, presentaciones, unidades);
//   - monto fijo: solo productos SIN presentaciones ni unidades de venta, y menor al precio.
//
// Los productos que no cumplen se omiten y se informan; el resto se aplica.
func (s *EcommerceService) SetDiscounts(ids []uint, mode string, value float64) (*DiscountResult, error) {
	mode = strings.TrimSpace(mode)
	if mode != DiscountPercent && mode != DiscountAmount {
		return nil, fmt.Errorf("tipo de descuento inválido")
	}
	value = round2(value)
	if !(value > 0) {
		return nil, fmt.Errorf("el descuento debe ser mayor a 0")
	}
	if mode == DiscountPercent && value >= 100 {
		return nil, fmt.Errorf("el porcentaje debe ser menor a 100")
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("selecciona al menos un producto")
	}
	if len(ids) > 500 {
		return nil, fmt.Errorf("máximo 500 productos por vez")
	}
	var products []database.TenantProduct
	if err := s.db.Where("id IN ? AND active = ? AND show_in_digital_catalog = ?", ids, true, true).Find(&products).Error; err != nil {
		return nil, err
	}
	opts := s.productsWithOptions(ids)
	res := &DiscountResult{Skipped: []string{}}
	found := map[uint]bool{}
	for _, p := range products {
		found[p.ID] = true
		if mode == DiscountAmount {
			if opts[p.ID] {
				res.Skipped = append(res.Skipped, p.Name+": tiene presentaciones o unidades de venta (usa porcentaje)")
				continue
			}
			if value >= p.SalePrice {
				res.Skipped = append(res.Skipped, fmt.Sprintf("%s: el descuento no puede ser mayor o igual al precio (S/ %.2f)", p.Name, p.SalePrice))
				continue
			}
		}
		row := database.TenantEcommerceProductDiscount{ProductID: p.ID, Mode: mode, Value: value}
		if err := s.db.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "product_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"mode", "value", "updated_at"}),
		}).Create(&row).Error; err != nil {
			return nil, err
		}
		res.Applied++
	}
	for _, id := range ids {
		if !found[id] {
			res.Skipped = append(res.Skipped, fmt.Sprintf("Producto #%d: no está activo en la tienda virtual", id))
		}
	}
	return res, nil
}

// ClearDiscounts quita el descuento de los productos indicados.
func (s *EcommerceService) ClearDiscounts(ids []uint) (int64, error) {
	if len(ids) == 0 {
		return 0, fmt.Errorf("selecciona al menos un producto")
	}
	r := s.db.Where("product_id IN ?", ids).Delete(&database.TenantEcommerceProductDiscount{})
	return r.RowsAffected, r.Error
}
