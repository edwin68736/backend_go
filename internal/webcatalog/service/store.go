package service

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	ecommerce "tukifac/internal/ecommerce/service"
	"tukifac/pkg/database"
)

// ImageURLBase única procedencia admitida para las imágenes de la tienda (las sube este módulo).
const ImageURLBase = "/storage/web-catalog/"

const (
	maxBanners = 8
	maxNotice  = 300
)

// Banner imagen del carrusel principal.
type Banner struct {
	ImageURL   string `json:"image_url"`
	Title      string `json:"title"`
	Subtitle   string `json:"subtitle"`
	ButtonText string `json:"button_text"`
	LinkURL    string `json:"link_url"`
	Active     bool   `json:"active"`
}

// StoreConfig lo que el panel puede configurar de la tienda; mismos conceptos que la tienda
// virtual de los tenants. Todo lo que hay aquí es público.
type StoreConfig struct {
	Disabled      bool   `json:"disabled"`
	StoreName     string `json:"store_name"`
	Tagline       string `json:"tagline"`
	Description   string `json:"description"`
	LogoURL       string `json:"logo_url"`
	WhatsApp      string `json:"whatsapp"`
	Phone         string `json:"phone"`
	Email         string `json:"email"`
	Address       string `json:"address"`
	Facebook      string `json:"facebook"`
	Youtube       string `json:"youtube"`
	Tiktok        string `json:"tiktok"`
	NoticeEnabled bool   `json:"notice_enabled"`
	NoticeMessage string `json:"notice_message"`

	PaymentMethods []ecommerce.PaymentMethod `json:"payment_methods"`

	// Portada (ver landing.go).
	Ribbon       string        `json:"ribbon"`
	PriceNote    string        `json:"price_note"`
	LandingPlans []LandingPlan `json:"landing_plans"`
	FAQs         []FAQ         `json:"faqs"`

	TemplateKey        string   `json:"template_key"`
	PrimaryColor       string   `json:"primary_color"`
	SecondaryColor     string   `json:"secondary_color"`
	FontFamily         string   `json:"font_family"`
	CardStyle          string   `json:"card_style"`
	CategoryStyle      string   `json:"category_style"`
	HeroStyle          string   `json:"hero_style"`
	BackgroundImageURL string   `json:"background_image_url"`
	Banners            []Banner `json:"banners"`
}

func defaultStore() StoreConfig {
	return StoreConfig{
		StoreName: "Tukifac", Tagline: "Impresoras y equipos para tu negocio",
		TemplateKey: "tukifac", PrimaryColor: "#19d07a", SecondaryColor: "#2e4f9e", FontFamily: "Poppins",
		CardStyle: "rounded", CategoryStyle: "pills", HeroStyle: "split",
		PaymentMethods: []ecommerce.PaymentMethod{}, Banners: []Banner{},
		LandingPlans: []LandingPlan{}, FAQs: defaultFAQs(),
	}
}

// Store ajustes guardados sobre los valores por defecto.
func (s *Service) Store() (StoreConfig, error) {
	cfg := defaultStore()
	var row database.WebCatalogSettings
	if err := s.db.Where("id = 1").Limit(1).Find(&row).Error; err != nil {
		return cfg, err
	}
	if row.Config != "" {
		if err := json.Unmarshal([]byte(row.Config), &cfg); err != nil {
			return defaultStore(), fmt.Errorf("configuración de la tienda ilegible: %w", err)
		}
	}
	return cfg, nil
}

// publicStore oculta lo desactivado: aviso apagado, medios de pago y banners inactivos.
func (s *Service) publicStore() (StoreConfig, error) {
	cfg, err := s.Store()
	if err != nil {
		return cfg, err
	}
	if !cfg.NoticeEnabled {
		cfg.NoticeMessage = ""
	}
	methods := []ecommerce.PaymentMethod{}
	for _, m := range cfg.PaymentMethods {
		if m.Enabled {
			methods = append(methods, m)
		}
	}
	banners := []Banner{}
	for _, b := range cfg.Banners {
		if b.Active {
			banners = append(banners, b)
		}
	}
	cfg.PaymentMethods, cfg.Banners = methods, banners
	return cfg, nil
}

var (
	hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	fonts    = []string{"Sora", "Inter", "Poppins", "Roboto", "Montserrat", "Lora", "Playfair Display", "Outfit"}
)

func validImage(u string) bool {
	name, ok := strings.CutPrefix(u, ImageURLBase)
	return u == "" || (ok && name != "" && !strings.ContainsAny(name, `/\?#`))
}

// validLink rechaza javascript:, data: y similares: el enlace se publica tal cual en la web.
func validLink(u string) bool {
	l := strings.ToLower(u)
	return u == "" || strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://") ||
		strings.HasPrefix(u, "#") || (strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//"))
}

func digits(v string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, v)
}

func (c StoreConfig) images() []string {
	out := []string{c.LogoURL, c.BackgroundImageURL}
	for _, b := range c.Banners {
		out = append(out, b.ImageURL)
	}
	return out
}

// SaveStore valida y guarda. Devuelve las imágenes que dejaron de usarse.
func (s *Service) SaveStore(in StoreConfig) (StoreConfig, []string, error) {
	for _, f := range []struct {
		v     *string
		max   int
		label string
	}{
		{&in.StoreName, 80, "el nombre de la tienda"}, {&in.Tagline, 120, "la frase corta"},
		{&in.Description, 1000, "la descripción"}, {&in.Phone, 30, "el teléfono"},
		{&in.Email, 120, "el correo"}, {&in.Address, 200, "la dirección"},
		{&in.NoticeMessage, maxNotice, "el aviso"},
	} {
		*f.v = strings.TrimSpace(*f.v)
		if len([]rune(*f.v)) > f.max {
			return in, nil, invalid(fmt.Sprintf("%s admite hasta %d caracteres", f.label, f.max))
		}
	}
	if in.StoreName == "" {
		return in, nil, invalid("escribe el nombre de la tienda")
	}
	if in.NoticeEnabled && in.NoticeMessage == "" {
		return in, nil, invalid("escribe el mensaje del aviso o desactívalo")
	}
	for _, u := range []*string{&in.Facebook, &in.Youtube, &in.Tiktok} {
		*u = strings.TrimSpace(*u)
		if *u != "" && (!strings.HasPrefix(*u, "https://") || len(*u) > 200) {
			return in, nil, invalid("los enlaces de redes deben empezar con https://")
		}
	}
	if err := normalizeLanding(&in); err != nil {
		return in, nil, err
	}
	phone := digits(in.WhatsApp)
	if len(phone) == 9 && phone[0] == '9' { // celular peruano sin código de país
		phone = "51" + phone
	}
	if phone != "" && (len(phone) < 10 || len(phone) > 15) {
		return in, nil, invalid("el WhatsApp debe incluir el código de país (ej. 51916996847)")
	}
	in.WhatsApp = phone
	methods, err := ecommerce.NormalizePaymentMethods(in.PaymentMethods)
	if err != nil {
		return in, nil, invalid(err.Error())
	}
	in.PaymentMethods = methods
	if !hexColor.MatchString(in.PrimaryColor) || !hexColor.MatchString(in.SecondaryColor) {
		return in, nil, invalid("los colores deben tener el formato #rrggbb")
	}
	if !slices.Contains(fonts, in.FontFamily) ||
		!slices.Contains([]string{"rounded", "square", "minimal"}, in.CardStyle) ||
		!slices.Contains([]string{"circles", "pills"}, in.CategoryStyle) ||
		!slices.Contains([]string{"split", "image"}, in.HeroStyle) || len(in.TemplateKey) > 30 {
		return in, nil, invalid("opción de diseño no válida")
	}
	if len(in.Banners) > maxBanners {
		return in, nil, invalid(fmt.Sprintf("máximo %d banners", maxBanners))
	}
	if in.Banners == nil {
		in.Banners = []Banner{}
	}
	for i := range in.Banners {
		b := &in.Banners[i]
		b.Title, b.Subtitle = strings.TrimSpace(b.Title), strings.TrimSpace(b.Subtitle)
		b.ButtonText, b.LinkURL = strings.TrimSpace(b.ButtonText), strings.TrimSpace(b.LinkURL)
		if b.ImageURL == "" {
			return in, nil, invalid("cada banner necesita una imagen")
		}
		if !validLink(b.LinkURL) {
			return in, nil, invalid("el enlace del banner debe empezar con https://, / o #")
		}
		if len([]rune(b.Title)) > 100 || len([]rune(b.Subtitle)) > 200 || len([]rune(b.ButtonText)) > 40 || len(b.LinkURL) > 300 {
			return in, nil, invalid("hay un texto de banner demasiado largo")
		}
	}
	for _, u := range in.images() {
		if !validImage(u) {
			return in, nil, invalid("imagen no válida")
		}
	}

	old, err := s.Store()
	if err != nil {
		old = defaultStore() // un JSON ilegible se reemplaza
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return in, nil, err
	}
	if err := s.db.Save(&database.WebCatalogSettings{ID: 1, Config: string(raw)}).Error; err != nil {
		return in, nil, err
	}
	keep := in.images()
	var removed []string
	for _, u := range old.images() {
		if u != "" && !slices.Contains(keep, u) {
			removed = append(removed, u)
		}
	}
	return in, removed, nil
}
