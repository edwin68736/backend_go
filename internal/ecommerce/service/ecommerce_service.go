package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	companyservice "tukifac/internal/company/service"
	productservice "tukifac/internal/products/service"
	"tukifac/pkg/database"
	"tukifac/pkg/supplies"

	"gorm.io/gorm"
)

type EcommerceService struct {
	db *gorm.DB
}

func NewEcommerceService(db *gorm.DB) *EcommerceService {
	return &EcommerceService{db: db}
}

// GetSettings carga la fila única (id=1); la crea con defaults si no existe.
func (s *EcommerceService) GetSettings() (*database.TenantEcommerceSettings, error) {
	var row database.TenantEcommerceSettings
	if err := s.db.First(&row, 1).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			row = database.TenantEcommerceSettings{ID: 1}
			if err := s.db.Create(&row).Error; err != nil {
				return nil, err
			}
			return &row, nil
		}
		return nil, err
	}
	return &row, nil
}

// ResolveWhatsAppNumber usa el número propio de la tienda si está configurado; si no, el
// teléfono general de la empresa (Ajustes → Empresa).
func (s *EcommerceService) ResolveWhatsAppNumber(settings *database.TenantEcommerceSettings) string {
	if settings.WhatsAppNumber != nil && strings.TrimSpace(*settings.WhatsAppNumber) != "" {
		return strings.TrimSpace(*settings.WhatsAppNumber)
	}
	cfg, err := companyservice.NewCompanyService(s.db).GetConfig()
	if err != nil || cfg == nil {
		return ""
	}
	return strings.TrimSpace(cfg.Phone)
}

// PublicContact son los únicos datos de la empresa que la tienda pública expone en el pie.
type PublicContact struct {
	Address string `json:"address"`
	Phone   string `json:"phone"`
	Email   string `json:"email"`
}

// ResolvePublicContact toma dirección, teléfono y correo de la configuración de empresa.
// El teléfono respeta el WhatsApp propio de la tienda si lo tiene (mismo criterio que el botón).
func (s *EcommerceService) ResolvePublicContact(settings *database.TenantEcommerceSettings) PublicContact {
	out := PublicContact{Phone: s.ResolveWhatsAppNumber(settings)}
	if cfg, err := companyservice.NewCompanyService(s.db).GetConfig(); err == nil && cfg != nil {
		out.Address = strings.TrimSpace(cfg.Address)
		out.Email = strings.TrimSpace(cfg.Email)
	}
	return out
}

// UpdateSettingsInput campos nil = no tocar (update parcial). WhatsAppNumber: puntero a puntero
// para distinguir "no enviado" (nil) de "enviado vacío = volver a heredar el teléfono general".
type UpdateSettingsInput struct {
	Enabled        *bool
	StoreName      *string
	Tagline        *string
	Description    *string
	WhatsAppNumber **string
	TemplateKey    *string
	PrimaryColor   *string
	SecondaryColor *string
	FontFamily     *string
	CardStyle      *string
	CategoryStyle  *string
	ShowStock      *bool
	HeroStyle      *string
	NoticeEnabled  *bool
	NoticeMessage  *string
	PaymentMethods *[]PaymentMethod
}

// MaxNoticeMessageLen largo máximo (en caracteres) del aviso de la tienda.
const MaxNoticeMessageLen = 300

// PublicNotice devuelve el aviso a mostrar en la tienda pública: solo si está activo y tiene texto.
// Si no, "" (la tienda no muestra modal). Nunca expone el mensaje de un aviso desactivado.
func PublicNotice(settings *database.TenantEcommerceSettings) string {
	if settings == nil || !settings.NoticeEnabled {
		return ""
	}
	return strings.TrimSpace(settings.NoticeMessage)
}

func (s *EcommerceService) UpdateSettings(input UpdateSettingsInput) (*database.TenantEcommerceSettings, error) {
	if _, err := s.GetSettings(); err != nil {
		return nil, err
	}
	upd := map[string]interface{}{}
	if input.Enabled != nil {
		upd["enabled"] = *input.Enabled
	}
	if input.StoreName != nil {
		upd["store_name"] = strings.TrimSpace(*input.StoreName)
	}
	if input.Tagline != nil {
		upd["tagline"] = strings.TrimSpace(*input.Tagline)
	}
	if input.Description != nil {
		upd["description"] = *input.Description
	}
	if input.WhatsAppNumber != nil {
		v := *input.WhatsAppNumber
		if v != nil && strings.TrimSpace(*v) == "" {
			v = nil
		}
		upd["whatsapp_number"] = v
	}
	if input.TemplateKey != nil {
		upd["template_key"] = strings.TrimSpace(*input.TemplateKey)
	}
	if input.PrimaryColor != nil {
		upd["primary_color"] = strings.TrimSpace(*input.PrimaryColor)
	}
	if input.SecondaryColor != nil {
		upd["secondary_color"] = strings.TrimSpace(*input.SecondaryColor)
	}
	if input.FontFamily != nil {
		upd["font_family"] = strings.TrimSpace(*input.FontFamily)
	}
	if input.CardStyle != nil {
		upd["card_style"] = strings.TrimSpace(*input.CardStyle)
	}
	if input.CategoryStyle != nil {
		upd["category_style"] = strings.TrimSpace(*input.CategoryStyle)
	}
	if input.ShowStock != nil {
		upd["show_stock"] = *input.ShowStock
	}
	if input.HeroStyle != nil {
		v := strings.TrimSpace(*input.HeroStyle)
		if v != "split" && v != "image" {
			return nil, fmt.Errorf("hero_style inválido: %q", v)
		}
		upd["hero_style"] = v
	}
	if input.NoticeMessage != nil {
		v := strings.TrimSpace(*input.NoticeMessage)
		if len([]rune(v)) > MaxNoticeMessageLen {
			return nil, fmt.Errorf("el mensaje del aviso no puede superar %d caracteres", MaxNoticeMessageLen)
		}
		upd["notice_message"] = v
	}
	if input.NoticeEnabled != nil {
		if *input.NoticeEnabled {
			msg := ""
			if input.NoticeMessage != nil {
				msg = strings.TrimSpace(*input.NoticeMessage)
			} else if cur, err := s.GetSettings(); err == nil {
				msg = strings.TrimSpace(cur.NoticeMessage)
			}
			if msg == "" {
				return nil, fmt.Errorf("escribe el mensaje del aviso para poder activarlo")
			}
		}
		upd["notice_enabled"] = *input.NoticeEnabled
	}
	if input.PaymentMethods != nil {
		ms, err := NormalizePaymentMethods(*input.PaymentMethods)
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(ms)
		if err != nil {
			return nil, err
		}
		upd["payment_methods_json"] = string(raw)
	}
	if len(upd) > 0 {
		if err := s.db.Model(&database.TenantEcommerceSettings{}).Where("id = ?", 1).Updates(upd).Error; err != nil {
			return nil, err
		}
	}
	return s.GetSettings()
}

func (s *EcommerceService) SetLogoURL(url string) error {
	return s.db.Model(&database.TenantEcommerceSettings{}).Where("id = ?", 1).Update("logo_url", url).Error
}

func (s *EcommerceService) SetBackgroundURL(url string) error {
	return s.db.Model(&database.TenantEcommerceSettings{}).Where("id = ?", 1).Update("background_image_url", url).Error
}

// ── Sliders ──────────────────────────────────────────────────────────

func (s *EcommerceService) ListSliders() ([]database.TenantEcommerceSlider, error) {
	var rows []database.TenantEcommerceSlider
	err := s.db.Order("sort_order ASC, id ASC").Find(&rows).Error
	return rows, err
}

func (s *EcommerceService) ListActiveSliders() ([]database.TenantEcommerceSlider, error) {
	var rows []database.TenantEcommerceSlider
	err := s.db.Where("active = ?", true).Order("sort_order ASC, id ASC").Find(&rows).Error
	return rows, err
}

type CreateSliderInput struct {
	ImageURL   string
	LinkURL    string
	Title      string
	Subtitle   string
	ButtonText string
}

func (s *EcommerceService) CreateSlider(input CreateSliderInput) (*database.TenantEcommerceSlider, error) {
	var maxOrder int
	s.db.Model(&database.TenantEcommerceSlider{}).Select("COALESCE(MAX(sort_order), 0)").Scan(&maxOrder)
	row := &database.TenantEcommerceSlider{
		ImageURL:   input.ImageURL,
		LinkURL:    input.LinkURL,
		Title:      input.Title,
		Subtitle:   input.Subtitle,
		ButtonText: input.ButtonText,
		SortOrder:  maxOrder + 1,
		Active:     true,
	}
	if err := s.db.Create(row).Error; err != nil {
		return nil, err
	}
	return row, nil
}

type UpdateSliderInput struct {
	LinkURL    *string
	Title      *string
	Subtitle   *string
	ButtonText *string
	Active     *bool
}

func (s *EcommerceService) UpdateSlider(id uint, input UpdateSliderInput) error {
	upd := map[string]interface{}{}
	if input.LinkURL != nil {
		upd["link_url"] = *input.LinkURL
	}
	if input.Title != nil {
		upd["title"] = *input.Title
	}
	if input.Subtitle != nil {
		upd["subtitle"] = *input.Subtitle
	}
	if input.ButtonText != nil {
		upd["button_text"] = *input.ButtonText
	}
	if input.Active != nil {
		upd["active"] = *input.Active
	}
	if len(upd) == 0 {
		return nil
	}
	return s.db.Model(&database.TenantEcommerceSlider{}).Where("id = ?", id).Updates(upd).Error
}

func (s *EcommerceService) DeleteSlider(id uint) error {
	return s.db.Delete(&database.TenantEcommerceSlider{}, id).Error
}

func (s *EcommerceService) ReorderSliders(orderedIDs []uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		for i, id := range orderedIDs {
			if err := tx.Model(&database.TenantEcommerceSlider{}).Where("id = ?", id).Update("sort_order", i+1).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// ── Catálogo público ─────────────────────────────────────────────────

type PublicCategory struct {
	ID       uint   `json:"id"`
	Name     string `json:"name"`
	ImageURL string `json:"image_url"`
}

// PriceBounds min/max de precio entre los productos publicados en el Catálogo Digital. Se
// calcula sin filtros (categoría/búsqueda/rango) para que el slider de precio tenga un rango
// estable en vez de saltar cada vez que el cliente filtra.
func (s *EcommerceService) PriceBounds() (float64, float64, error) {
	var row struct {
		Min float64
		Max float64
	}
	err := s.db.Table("tenant_products").
		Select("COALESCE(MIN(sale_price), 0) AS min, COALESCE(MAX(sale_price), 0) AS max").
		Where("show_in_digital_catalog = ? AND active = ? AND deleted_at IS NULL", true, true).
		Scopes(supplies.Exclude(s.db)).
		Scan(&row).Error
	return row.Min, row.Max, err
}

// PublicCategories categorías con al menos un producto activo publicado en el catálogo. La tienda es de todo el negocio, sin
// mirar sucursal: muestra las categorías de todas las sucursales y UNIFICA por nombre las repetidas (la «Bebidas» de cada
// local sale una sola vez, con el id de la primera; ver PublicCategoryIDsLike para filtrar por ella).
func (s *EcommerceService) PublicCategories() ([]PublicCategory, error) {
	var rows []struct {
		ID        uint
		Name      string
		ImageURL  string
		SortOrder int
	}
	published := "p.show_in_digital_catalog = ? AND p.active = ? AND p.deleted_at IS NULL"
	if supplies.Ready(s.db) {
		published += " AND " + supplies.NotSupplySQL("p")
	}
	err := s.db.Table("tenant_categories c").
		Select("DISTINCT c.id, c.name, c.image_url, c.sort_order").
		Joins("JOIN tenant_products p ON p.category_id = c.id").
		Where(published, true, true).
		Where("c.deleted_at IS NULL").
		Order("c.sort_order ASC, c.name ASC, c.id ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]PublicCategory, 0, len(rows))
	seen := map[string]int{} // nombre en minúsculas → posición en out
	for _, r := range rows {
		key := strings.ToLower(strings.TrimSpace(r.Name))
		if i, ok := seen[key]; ok {
			if out[i].ImageURL == "" {
				out[i].ImageURL = r.ImageURL // la primera con imagen la aporta
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, PublicCategory{ID: r.ID, Name: r.Name, ImageURL: r.ImageURL})
	}
	return out, nil
}

// PublicCategoryIDsLike ids de todas las categorías que se llaman igual que la dada (la unificación de PublicCategories).
// Una sola, la propia, si no se repite.
func (s *EcommerceService) PublicCategoryIDsLike(categoryID uint) []uint {
	var cat database.TenantCategory
	if err := s.db.Select("id", "name").First(&cat, categoryID).Error; err != nil {
		return []uint{categoryID}
	}
	var ids []uint
	if err := s.db.Model(&database.TenantCategory{}).
		Where("LOWER(name) = ?", strings.ToLower(strings.TrimSpace(cat.Name))).Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
		return []uint{categoryID}
	}
	return ids
}

// PublicProductGallery imágenes de un producto publicado en el Catálogo Digital: la principal primero y
// después las de la galería, en orden. Un producto no publicado o inactivo no existe para el público.
func (s *EcommerceService) PublicProductGallery(productID uint) ([]string, error) {
	var p database.TenantProduct
	if err := s.db.Select("id", "image_url").
		Where("id = ? AND show_in_digital_catalog = ? AND active = ?", productID, true, true).
		Scopes(supplies.Exclude(s.db)).
		First(&p).Error; err != nil {
		return nil, errors.New("producto no encontrado")
	}
	urls := make([]string, 0, 1+database.MaxProductGalleryImages)
	if u := strings.TrimSpace(p.ImageURL); u != "" {
		urls = append(urls, u)
	}
	var extra []string
	if err := s.db.Model(&database.TenantProductImage{}).Where("product_id = ?", productID).
		Order("sort_order ASC, id ASC").Pluck("url", &extra).Error; err != nil {
		return nil, err
	}
	for _, u := range extra {
		if u = strings.TrimSpace(u); u != "" {
			urls = append(urls, u)
		}
	}
	return urls, nil
}

// PublicProducts reusa ProductService.ListReport (ya trae stock_total/stock_by_branch) filtrando
// solo lo publicado en el Catálogo Digital. Cuando showStock=false (Módulos → Tienda Virtual →
// General → "Mostrar stock") el stock/disponibilidad se despoja de la respuesta pública: no basta
// con ocultarlo solo en el frontend, esto viaja sin autenticación.
func (s *EcommerceService) PublicProducts(query string, categoryID uint, minPrice, maxPrice *float64, page, perPage int, showStock bool) ([]PublicProductItem, int64, error) {
	psvc := productservice.NewProductService(s.db)
	params := productservice.ProductListParams{
		Query:                    query,
		ActiveOnly:               true,
		ShowInDigitalCatalogOnly: true,
		ExcludeCombos:            true, // v1: sin combos/configurables en la tienda pública
		MinPrice:                 minPrice,
		MaxPrice:                 maxPrice,
		SortBy:                   s.storeSortBy(), // número de orden de la tienda; luego agrupado por categoría
	}
	if categoryID > 0 {
		// Las categorías repetidas por nombre (una por sucursal) se ven como una sola en la tienda.
		params.CategoryIDs = s.PublicCategoryIDsLike(categoryID)
	}
	if perPage > 0 {
		if page < 1 {
			page = 1
		}
		params.Limit = perPage
		params.Offset = (page - 1) * perPage
	}
	rawItems, total, err := psvc.ListReport(params)
	if err != nil {
		return nil, total, err
	}
	items := s.withDiscounts(rawItems)
	ids := make([]uint, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	withUnits := map[uint]bool{}
	if len(ids) > 0 {
		var unitProducts []uint
		s.db.Model(&database.TenantProductSaleUnit{}).Where("product_id IN ? AND active = ?", ids, true).Distinct().Pluck("product_id", &unitProducts)
		for _, id := range unitProducts {
			withUnits[id] = true
		}
	}
	for i := range items {
		items[i].HasSaleUnits = withUnits[items[i].ID]
		// PurchasePrice (costo/precio de compra) es dato interno del tenant: nunca debe viajar en
		// esta respuesta pública sin autenticación, sin importar la config de "Mostrar stock".
		items[i].PurchasePrice = 0
		// Esta respuesta no requiere autenticación: NUNCA expone el stock por sucursal, el nombre de las sucursales ni los
		// números de serie (datos internos del tenant), sin importar "Mostrar stock". La tienda solo usa stock_total.
		items[i].StockByBranch = nil
		items[i].Serials = nil
		items[i].SerialCount = 0
		if showStock {
			items[i].StockByPresentation = aggregatePresentationStock(items[i].StockByPresentation)
		} else {
			items[i].StockTotal = 0
			items[i].StockByPresentation = nil
		}
	}
	return items, total, nil
}

// aggregatePresentationStock suma el stock de cada presentación entre sucursales y descarta la identidad de la sucursal
// (branch_id=0, sin nombre): se conserva la disponibilidad por presentación sin revelar cómo se reparte el inventario.
func aggregatePresentationStock(rows []productservice.PresentationStockRow) []productservice.PresentationStockRow {
	if len(rows) == 0 {
		return nil
	}
	order := make([]uint, 0, len(rows))
	byID := map[uint]*productservice.PresentationStockRow{}
	for _, r := range rows {
		agg, ok := byID[r.PresentationID]
		if !ok {
			agg = &productservice.PresentationStockRow{PresentationID: r.PresentationID, PresentationName: r.PresentationName}
			byID[r.PresentationID] = agg
			order = append(order, r.PresentationID)
		}
		agg.Quantity += r.Quantity
	}
	out := make([]productservice.PresentationStockRow, 0, len(order))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	return out
}

// ── Pedidos ──────────────────────────────────────────────────────────

type OrderItemInput struct {
	ProductID uint    `json:"product_id"`
	Name      string  `json:"name"`
	Quantity  float64 `json:"quantity"`
	UnitPrice float64 `json:"unit_price"`
	// Elección del cliente (solo IDs: el servidor resuelve nombre y precio, ver order_options.go).
	PresentationID    *uint  `json:"presentation_id,omitempty"`
	SaleUnitID        *uint  `json:"sale_unit_id,omitempty"`
	ModifierOptionIDs []uint `json:"modifier_option_ids,omitempty"`
	// ModifiersJSON/Detail los arma el servidor al guardar el pedido; se copian a la venta al convertir.
	ModifiersJSON string `json:"modifiers_json,omitempty"`
	Detail        string `json:"detail,omitempty"`
}

type CreateOrderInput struct {
	CustomerName  string
	CustomerPhone string
	Items         []OrderItemInput
}

func (s *EcommerceService) CreateOrder(input CreateOrderInput) (*database.TenantEcommerceOrder, error) {
	if len(input.Items) == 0 {
		return nil, fmt.Errorf("el pedido no tiene productos")
	}
	if strings.TrimSpace(input.CustomerName) == "" {
		return nil, fmt.Errorf("el nombre del cliente es obligatorio")
	}
	if strings.TrimSpace(input.CustomerPhone) == "" {
		return nil, fmt.Errorf("el celular del cliente es obligatorio")
	}
	total := 0.0
	for i, raw := range input.Items {
		// El precio lo calcula el servidor a partir de la elección (presentación, unidad, extras):
		// el cliente de la tienda pública nunca decide cuánto cuesta.
		it, err := s.resolveOrderItem(raw)
		if err != nil {
			return nil, err
		}
		input.Items[i] = it
		// Precio real obligatorio: si no se corrige aquí, el pedido se guarda igual y el error
		// solo aparece tarde, al convertirlo a venta (SaleService.Create lo rechaza).
		if !(it.UnitPrice > 0) {
			label := strings.TrimSpace(it.Name)
			if label == "" {
				label = "un producto del pedido"
			}
			return nil, fmt.Errorf("'%s' no tiene un precio de venta válido (S/ 0.00)", label)
		}
		total += it.Quantity * it.UnitPrice
	}
	if err := s.validateOrderStock(input.Items); err != nil {
		return nil, err
	}
	itemsJSON, err := json.Marshal(input.Items)
	if err != nil {
		return nil, err
	}
	order := &database.TenantEcommerceOrder{
		CustomerName:  strings.TrimSpace(input.CustomerName),
		CustomerPhone: strings.TrimSpace(input.CustomerPhone),
		ItemsJSON:     string(itemsJSON),
		Total:         total,
		Status:        "nuevo",
	}
	if err := s.db.Create(order).Error; err != nil {
		return nil, err
	}
	return order, nil
}

func (s *EcommerceService) ListOrders(status string, limit int) ([]database.TenantEcommerceOrder, error) {
	q := s.db.Model(&database.TenantEcommerceOrder{})
	if status != "" && status != "all" {
		q = q.Where("status = ?", status)
	}
	if limit <= 0 {
		limit = 100
	}
	var rows []database.TenantEcommerceOrder
	err := q.Order("created_at DESC").Limit(limit).Find(&rows).Error
	return rows, err
}

var validOrderStatuses = map[string]bool{"nuevo": true, "atendido": true, "cerrado": true, "cancelado": true}

func (s *EcommerceService) UpdateOrderStatus(id uint, status string) error {
	if !validOrderStatuses[status] {
		return fmt.Errorf("estado inválido")
	}
	return s.db.Model(&database.TenantEcommerceOrder{}).Where("id = ?", id).Update("status", status).Error
}
