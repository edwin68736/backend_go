// Package service: avisos globales. Sanitiza el HTML al guardar y entrega el aviso vigente a los tenants.
package service

import (
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"tukifac/pkg/database"

	"github.com/microcosm-cc/bluemonday"
	"gorm.io/gorm"
)

var ErrNotFound = errors.New("aviso no encontrado")

type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func IsValidation(err error) (*ValidationError, bool) {
	var v *ValidationError
	if errors.As(err, &v) {
		return v, true
	}
	return nil, false
}

const (
	MaxTitleLen = 150
	MaxBodyLen  = 20000
)

var cssSafe = regexp.MustCompile(`(?i)^(#[0-9a-f]{3,8}|[a-z]{3,20}|rgba?\([0-9., %]+\)|[0-9.]{1,4}(px|em|rem|%)|bold|normal|italic|underline|none|center|left|right|justify)$`)

var policy = buildPolicy()

// buildPolicy: lista blanca de HTML simple. Sin script, iframe, img, on*, javascript: ni data:. Los enlaces
// salen con target=_blank y rel="noopener noreferrer".
func buildPolicy() *bluemonday.Policy {
	p := bluemonday.NewPolicy()
	p.AllowElements("p", "br", "strong", "b", "em", "i", "u", "s", "span", "div", "h1", "h2", "h3", "h4", "ul", "ol", "li", "blockquote", "hr", "small")
	p.AllowAttrs("href").OnElements("a")
	p.AllowURLSchemes("http", "https", "mailto")
	p.RequireParseableURLs(true)
	p.AllowRelativeURLs(false)
	p.RequireNoReferrerOnLinks(true)
	p.AddTargetBlankToFullyQualifiedLinks(true)
	p.AllowStyles("color", "background-color", "font-size", "font-weight", "font-style", "text-decoration", "text-align").
		Matching(cssSafe).Globally()
	return p
}

// SanitizeHTML devuelve el HTML permitido; todo lo demás se elimina.
func SanitizeHTML(raw string) string {
	out := policy.Sanitize(raw)
	// Los <a mailto:> no son "fully qualified"; asegura rel en todos los enlaces.
	return strings.TrimSpace(out)
}

// View es lo que reciben los clientes: solo lo necesario para mostrar y recordar "visto".
type View struct {
	ID       uint   `json:"id"`
	Revision int    `json:"revision"`
	Title    string `json:"title"`
	BodyHTML string `json:"body_html"`
}

type Input struct {
	Title    string
	Body     string
	Product  string
	StartsAt *time.Time
	EndsAt   *time.Time
	By       uint
}

type Service struct{ db *gorm.DB }

func New(db *gorm.DB) *Service { return &Service{db: db} }

// ── caché del aviso vigente (la central es otra BD: no se consulta en cada request de cada tenant) ──

const cacheTTL = 60 * time.Second

type cacheEntry struct {
	view *View
	at   time.Time
}

var (
	cacheMu sync.Mutex
	cache   = map[string]cacheEntry{}
)

func invalidateCache() {
	cacheMu.Lock()
	cache = map[string]cacheEntry{}
	cacheMu.Unlock()
}

func normProduct(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case database.AnnouncementProductTukifac:
		return database.AnnouncementProductTukifac
	case database.AnnouncementProductTukichef:
		return database.AnnouncementProductTukichef
	}
	return database.AnnouncementProductAll
}

// Active devuelve el aviso vigente más reciente para el producto (nil si no hay). Ante cualquier error
// devuelve nil: un aviso nunca debe romper la respuesta que lo lleva.
func (s *Service) Active(product string, now time.Time) *View {
	product = normProduct(product)
	cacheMu.Lock()
	if e, ok := cache[product]; ok && now.Sub(e.at) < cacheTTL {
		cacheMu.Unlock()
		return e.view
	}
	cacheMu.Unlock()

	var rows []database.Announcement
	err := s.db.Where("active = ? AND (starts_at IS NULL OR starts_at <= ?) AND (ends_at IS NULL OR ends_at > ?) AND product IN ?",
		true, now, now, []string{database.AnnouncementProductAll, product}).
		Order("id DESC").Limit(1).Find(&rows).Error
	if err != nil {
		return nil
	}
	var v *View
	if len(rows) > 0 {
		r := rows[0]
		v = &View{ID: r.ID, Revision: r.Revision, Title: r.Title, BodyHTML: r.BodyHTML}
	}
	cacheMu.Lock()
	cache[product] = cacheEntry{view: v, at: now}
	cacheMu.Unlock()
	return v
}

// ── superadmin ──

func (s *Service) List() ([]database.Announcement, error) {
	var rows []database.Announcement
	err := s.db.Order("id DESC").Find(&rows).Error
	return rows, err
}

func validate(in *Input) (string, error) {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" || len([]rune(in.Title)) > MaxTitleLen {
		return "", &ValidationError{"El título es obligatorio (máx. 150 caracteres)"}
	}
	if len(in.Body) > MaxBodyLen {
		return "", &ValidationError{"El mensaje es demasiado largo (máx. 20 000 caracteres)"}
	}
	clean := SanitizeHTML(in.Body)
	if strings.TrimSpace(bluemonday.StrictPolicy().Sanitize(clean)) == "" {
		return "", &ValidationError{"El mensaje no tiene contenido visible"}
	}
	if in.Product = strings.ToLower(strings.TrimSpace(in.Product)); in.Product == "" {
		in.Product = database.AnnouncementProductAll
	}
	if normProduct(in.Product) != in.Product {
		return "", &ValidationError{"Destinatario inválido (all, tukifac o tukichef)"}
	}
	if in.StartsAt != nil && in.EndsAt != nil && !in.EndsAt.After(*in.StartsAt) {
		return "", &ValidationError{"La vigencia «hasta» debe ser posterior a «desde»"}
	}
	return clean, nil
}

// Create guarda un aviso nuevo. Siempre nace INACTIVO: activarlo es una acción aparte y confirmada.
func (s *Service) Create(in Input) (*database.Announcement, error) {
	clean, err := validate(&in)
	if err != nil {
		return nil, err
	}
	row := database.Announcement{
		Title: in.Title, BodyRaw: in.Body, BodyHTML: clean, Product: in.Product,
		StartsAt: in.StartsAt, EndsAt: in.EndsAt, Revision: 1, CreatedBy: in.By, UpdatedBy: in.By,
	}
	if err := s.db.Create(&row).Error; err != nil {
		return nil, err
	}
	invalidateCache()
	return &row, nil
}

// Update edita un aviso; si cambia título o contenido sube la revisión (vuelve a mostrarse).
func (s *Service) Update(id uint, in Input) (*database.Announcement, error) {
	var row database.Announcement
	if err := s.db.First(&row, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	clean, err := validate(&in)
	if err != nil {
		return nil, err
	}
	if row.Title != in.Title || row.BodyHTML != clean {
		row.Revision++
	}
	row.Title, row.BodyRaw, row.BodyHTML, row.Product = in.Title, in.Body, clean, in.Product
	row.StartsAt, row.EndsAt, row.UpdatedBy = in.StartsAt, in.EndsAt, in.By
	if err := s.db.Save(&row).Error; err != nil {
		return nil, err
	}
	invalidateCache()
	return &row, nil
}

func (s *Service) SetActive(id uint, active bool, by uint) (*database.Announcement, error) {
	var row database.Announcement
	if err := s.db.First(&row, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	row.Active, row.UpdatedBy = active, by
	if err := s.db.Save(&row).Error; err != nil {
		return nil, err
	}
	invalidateCache()
	return &row, nil
}

func (s *Service) Delete(id uint) error {
	res := s.db.Delete(&database.Announcement{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	invalidateCache()
	return nil
}
