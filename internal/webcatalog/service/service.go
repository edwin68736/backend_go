// Package service contiene las reglas del catálogo web de la empresa (vitrina de tukifac.com).
package service

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"tukifac/pkg/database"

	"gorm.io/gorm"
)

const (
	MaxImagesPerItem  = 6
	maxDescriptionLen = 4000
)

// ErrValidation errores que se muestran tal cual al usuario (400).
var ErrValidation = errors.New("validación")

func invalid(msg string) error { return fmt.Errorf("%w%s", ErrValidation, ": "+msg) }

// Message texto del error sin el prefijo interno.
func Message(err error) string { return strings.TrimPrefix(err.Error(), ErrValidation.Error()+": ") }

type Service struct{ db *gorm.DB }

func New(db *gorm.DB) *Service { return &Service{db: db} }

// Row producto o combo de equipos con su ficha web (si la tiene), para el panel central.
type Row struct {
	SourceKind     string   `json:"source_kind"`
	SourceID       uint     `json:"source_id"`
	Code           string   `json:"code"`
	Name           string   `json:"name"`
	Kind           string   `json:"kind"` // equipo | consumible | etiqueta | accesorio | combo
	ReferencePrice float64  `json:"reference_price"`
	SourceActive   bool     `json:"source_active"`
	Visible        bool     `json:"visible"`
	Featured       bool     `json:"featured"`
	Title          string   `json:"title"`
	Description    string   `json:"description"`
	Price          float64  `json:"price"`
	OldPrice       float64  `json:"old_price"`
	CategoryID     *uint    `json:"category_id"`
	Sort           int      `json:"sort"`
	Images         []string `json:"images"`
}

type sourceKey struct {
	kind string
	id   uint
}

// List devuelve todos los productos y combos de equipos con el estado de su ficha web.
func (s *Service) List() ([]Row, error) {
	var products []database.EquipProduct
	if err := s.db.Order("name").Find(&products).Error; err != nil {
		return nil, err
	}
	var combos []database.EquipCombo
	if err := s.db.Order("name").Find(&combos).Error; err != nil {
		return nil, err
	}
	var items []database.WebCatalogItem
	if err := s.db.Find(&items).Error; err != nil {
		return nil, err
	}
	byKey := make(map[sourceKey]database.WebCatalogItem, len(items))
	for _, it := range items {
		byKey[sourceKey{it.SourceKind, it.SourceID}] = it
	}
	merge := func(r Row) Row {
		r.Images = []string{}
		it, ok := byKey[sourceKey{r.SourceKind, r.SourceID}]
		if !ok {
			return r
		}
		r.Visible, r.Featured, r.Title, r.Description = it.Visible, it.Featured, it.Title, it.Description
		r.Price, r.OldPrice, r.CategoryID, r.Sort = it.Price, it.OldPrice, it.CategoryID, it.Sort
		if len(it.Images) > 0 {
			r.Images = it.Images
		}
		return r
	}
	rows := make([]Row, 0, len(products)+len(combos))
	for _, p := range products {
		rows = append(rows, merge(Row{SourceKind: database.WebCatalogSourceProduct, SourceID: p.ID, Code: p.Code,
			Name: p.Name, Kind: p.Kind, ReferencePrice: p.ReferencePrice, SourceActive: p.Active}))
	}
	for _, c := range combos {
		rows = append(rows, merge(Row{SourceKind: database.WebCatalogSourceCombo, SourceID: c.ID, Code: c.Code,
			Name: c.Name, Kind: "combo", ReferencePrice: c.ReferencePrice, SourceActive: c.Active}))
	}
	return rows, nil
}

// ItemInput cambios de una ficha; nil = no tocar.
type ItemInput struct {
	Visible     *bool     `json:"visible"`
	Featured    *bool     `json:"featured"`
	Title       *string   `json:"title"`
	Description *string   `json:"description"`
	Price       *float64  `json:"price"`
	OldPrice    *float64  `json:"old_price"`
	CategoryID  *uint     `json:"category_id"` // 0 = sin categoría
	Sort        *int      `json:"sort"`
	Images      *[]string `json:"images"` // solo reordenar o quitar fotos ya subidas
}

// item devuelve la ficha de un producto/combo existente, sin guardarla todavía si es nueva.
func (s *Service) item(db *gorm.DB, kind string, id uint) (database.WebCatalogItem, error) {
	it := database.WebCatalogItem{SourceKind: kind, SourceID: id}
	var source any
	switch kind {
	case database.WebCatalogSourceProduct:
		source = &database.EquipProduct{}
	case database.WebCatalogSourceCombo:
		source = &database.EquipCombo{}
	default:
		return it, invalid("tipo de producto inválido")
	}
	var n int64
	if err := db.Model(source).Where("id = ?", id).Count(&n).Error; err != nil {
		return it, err
	}
	if n == 0 {
		return it, invalid("el producto no existe")
	}
	err := db.Where("source_kind = ? AND source_id = ?", kind, id).First(&it).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return it, err
	}
	return it, nil
}

// Save crea o actualiza la ficha. Devuelve las fotos que dejaron de usarse para borrarlas del disco.
func (s *Service) Save(kind string, id uint, in ItemInput) (database.WebCatalogItem, []string, error) {
	it, err := s.item(s.db, kind, id)
	if err != nil {
		return it, nil, err
	}
	if in.Visible != nil {
		it.Visible = *in.Visible
	}
	if in.Featured != nil {
		it.Featured = *in.Featured
	}
	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		if len([]rune(t)) > 150 {
			return it, nil, invalid("el título admite hasta 150 caracteres")
		}
		it.Title = t
	}
	if in.Description != nil {
		d := strings.TrimSpace(*in.Description)
		if len([]rune(d)) > maxDescriptionLen {
			return it, nil, invalid(fmt.Sprintf("la descripción admite hasta %d caracteres", maxDescriptionLen))
		}
		it.Description = d
	}
	if in.Price != nil {
		it.Price = *in.Price
	}
	if in.OldPrice != nil {
		it.OldPrice = *in.OldPrice
	}
	if it.Price < 0 || it.OldPrice < 0 {
		return it, nil, invalid("los precios no pueden ser negativos")
	}
	if in.Sort != nil {
		it.Sort = *in.Sort
	}
	if in.CategoryID != nil {
		if *in.CategoryID == 0 {
			it.CategoryID = nil
		} else {
			var n int64
			if err := s.db.Model(&database.WebCatalogCategory{}).Where("id = ?", *in.CategoryID).Count(&n).Error; err != nil {
				return it, nil, err
			}
			if n == 0 {
				return it, nil, invalid("la categoría no existe")
			}
			it.CategoryID = in.CategoryID
		}
	}
	var removed []string
	if in.Images != nil {
		next := []string{}
		for _, u := range *in.Images {
			if !slices.Contains(it.Images, u) {
				return it, nil, invalid("solo se pueden reordenar o quitar fotos ya subidas")
			}
			if !slices.Contains(next, u) {
				next = append(next, u)
			}
		}
		for _, u := range it.Images {
			if !slices.Contains(next, u) {
				removed = append(removed, u)
			}
		}
		it.Images = next
	}
	if err := s.db.Save(&it).Error; err != nil {
		return it, nil, err
	}
	return it, removed, nil
}

// AddImage agrega una foto ya guardada en disco.
func (s *Service) AddImage(kind string, id uint, url string) (database.WebCatalogItem, error) {
	it, err := s.item(s.db, kind, id)
	if err != nil {
		return it, err
	}
	if len(it.Images) >= MaxImagesPerItem {
		return it, invalid(fmt.Sprintf("máximo %d fotos por producto", MaxImagesPerItem))
	}
	it.Images = append(it.Images, url)
	return it, s.db.Save(&it).Error
}

// ── Categorías ─────────────────────────────────────────────────────────────

func (s *Service) Categories() ([]database.WebCatalogCategory, error) {
	out := []database.WebCatalogCategory{}
	err := s.db.Order("sort, name").Find(&out).Error
	return out, err
}

// SaveCategory crea (id 0) o renombra/reordena una categoría.
func (s *Service) SaveCategory(id uint, name string, order int, image *string) (database.WebCatalogCategory, error) {
	cat := database.WebCatalogCategory{}
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 100 {
		return cat, invalid("escribe el nombre de la categoría (hasta 100 caracteres)")
	}
	if id > 0 {
		if err := s.db.First(&cat, id).Error; err != nil {
			return cat, invalid("la categoría no existe")
		}
	}
	var n int64
	if err := s.db.Model(&database.WebCatalogCategory{}).Where("LOWER(name) = LOWER(?) AND id <> ?", name, id).Count(&n).Error; err != nil {
		return cat, err
	}
	if n > 0 {
		return cat, invalid("ya existe una categoría con ese nombre")
	}
	cat.Name, cat.Sort = name, order
	if image != nil {
		if !validImage(*image) {
			return cat, invalid("imagen no válida")
		}
		cat.ImageURL = *image
	}
	return cat, s.db.Save(&cat).Error
}

// DeleteCategory borra la categoría y deja sus productos sin categoría.
func (s *Service) DeleteCategory(id uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&database.WebCatalogItem{}).Where("category_id = ?", id).Update("category_id", nil).Error; err != nil {
			return err
		}
		return tx.Delete(&database.WebCatalogCategory{}, id).Error
	})
}

// ── Vitrina pública ────────────────────────────────────────────────────────

type PublicCategory struct {
	ID       uint   `json:"id"`
	Name     string `json:"name"`
	ImageURL string `json:"image_url,omitempty"`
}

// PublicProduct lo único que sale a internet: nunca stock, notas ni códigos internos.
type PublicProduct struct {
	ID          uint     `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Price       float64  `json:"price"`
	OldPrice    float64  `json:"old_price,omitempty"`
	CategoryID  *uint    `json:"category_id"`
	Featured    bool     `json:"featured"`
	Images      []string `json:"images"`
}

type PublicCatalog struct {
	Store      StoreConfig      `json:"store"`
	Plans      []PublicPlan     `json:"plans"`
	Categories []PublicCategory `json:"categories"`
	Products   []PublicProduct  `json:"products"`
}

// Public arma la vitrina: fichas visibles cuyo producto de equipos sigue activo y tiene precio.
func (s *Service) Public() (PublicCatalog, error) {
	out := PublicCatalog{Categories: []PublicCategory{}, Products: []PublicProduct{}}
	var err error
	if out.Store, err = s.publicStore(); err != nil {
		return out, err
	}
	if out.Plans, err = s.publicPlans(out.Store); err != nil {
		return out, err
	}
	out.Store.LandingPlans = nil // ya van resueltos en Plans
	if out.Store.Disabled {
		return out, nil
	}
	rows, err := s.List()
	if err != nil {
		return out, err
	}
	ids := map[sourceKey]uint{}
	var items []database.WebCatalogItem
	if err := s.db.Where("visible = ?", true).Find(&items).Error; err != nil {
		return out, err
	}
	for _, it := range items {
		ids[sourceKey{it.SourceKind, it.SourceID}] = it.ID
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Featured != rows[j].Featured {
			return rows[i].Featured
		}
		return rows[i].Sort < rows[j].Sort
	})
	used := map[uint]bool{}
	for _, r := range rows {
		if !r.Visible || !r.SourceActive {
			continue
		}
		p := PublicProduct{ID: ids[sourceKey{r.SourceKind, r.SourceID}], Name: r.Title, Description: r.Description,
			Price: r.Price, OldPrice: r.OldPrice, CategoryID: r.CategoryID, Featured: r.Featured, Images: r.Images}
		if p.Name == "" {
			p.Name = r.Name
		}
		if p.Price == 0 {
			p.Price = r.ReferencePrice
		}
		if p.Price <= 0 {
			continue
		}
		if p.OldPrice <= p.Price {
			p.OldPrice = 0
		}
		if p.CategoryID != nil {
			used[*p.CategoryID] = true
		}
		out.Products = append(out.Products, p)
	}
	cats, err := s.Categories()
	if err != nil {
		return out, err
	}
	for _, c := range cats {
		if used[c.ID] {
			out.Categories = append(out.Categories, PublicCategory{ID: c.ID, Name: c.Name, ImageURL: c.ImageURL})
		}
	}
	return out, nil
}
