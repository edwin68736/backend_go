package service

import (
	"fmt"
	"strings"

	"tukifac/pkg/database"
	"tukifac/pkg/saas"
)

const (
	maxFAQs         = 20
	maxPlanFeatures = 8
)

// LandingPlan lo que la portada agrega a un plan SaaS. Precio, descuentos, límites y módulos salen
// siempre de la sección Planes del panel: aquí no se escriben.
type LandingPlan struct {
	PlanID    uint     `json:"plan_id"`
	Hidden    bool     `json:"hidden"`
	Highlight bool     `json:"highlight"`
	Tagline   string   `json:"tagline"`
	Features  []string `json:"features"`
}

// FAQ pregunta frecuente de la portada.
type FAQ struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// PublicCycle periodo que se puede contratar, con su importe ya calculado.
type PublicCycle struct {
	Months int     `json:"months"`
	Total  float64 `json:"total"`
	Gross  float64 `json:"gross"`
}

// PublicPlan plan tal como se publica en la portada. En usuarios, sucursales y productos, 0 = ilimitado.
type PublicPlan struct {
	ID        uint          `json:"id"`
	Name      string        `json:"name"`
	Tagline   string        `json:"tagline"`
	Highlight bool          `json:"highlight"`
	Price     float64       `json:"price"`
	Documents int           `json:"documents"` // al mes
	Unlimited bool          `json:"unlimited_documents"`
	Users     int           `json:"users"`
	Branches  int           `json:"branches"`
	Products  int           `json:"products"`
	Features  []string      `json:"features"`
	Modules   []string      `json:"modules"`
	Cycles    []PublicCycle `json:"cycles"`
}

func defaultFAQs() []FAQ {
	return []FAQ{
		{"¿Necesitas soporte?", "Escríbenos y un asesor te ayuda."},
		{"¿Dónde me registro?", "Escríbenos y un asesor crea la cuenta de tu empresa."},
		{"Ya tengo un facturador, ¿se reinician mis correlativos?", "No es necesario: las series pueden continuar desde tu último número."},
		{"¿Cómo puedo probar el sistema?", "Agenda una demostración con un asesor comercial y te guiamos en el uso."},
		{"¿Cuántos usuarios puedo tener?", "Depende del plan: lo ves en la tabla de precios."},
		{"¿Tengo segura mi información?", "Cada empresa trabaja con su propia información y sus propios usuarios."},
		{"¿Qué pasa si SUNAT no acepta mi boleta?", "El sistema muestra el motivo para que la corrijas y la reenvíes dentro del plazo."},
		{"¿Venden los equipos?", "Sí: impresoras, lectores, gavetas y más, en la sección Productos."},
	}
}

func normalizeLanding(in *StoreConfig) error {
	in.Ribbon, in.PriceNote = strings.TrimSpace(in.Ribbon), strings.TrimSpace(in.PriceNote)
	if len([]rune(in.Ribbon)) > 160 || len([]rune(in.PriceNote)) > 30 {
		return invalid("la cinta admite 160 caracteres y la nota de precio 30")
	}
	if len(in.FAQs) > maxFAQs {
		return invalid(fmt.Sprintf("máximo %d preguntas frecuentes", maxFAQs))
	}
	faqs := []FAQ{}
	for _, f := range in.FAQs {
		f.Question, f.Answer = strings.TrimSpace(f.Question), strings.TrimSpace(f.Answer)
		if f.Question == "" && f.Answer == "" {
			continue
		}
		if f.Question == "" || f.Answer == "" {
			return invalid("cada pregunta frecuente necesita pregunta y respuesta")
		}
		if len([]rune(f.Question)) > 160 || len([]rune(f.Answer)) > 600 {
			return invalid("hay una pregunta frecuente demasiado larga")
		}
		faqs = append(faqs, f)
	}
	in.FAQs = faqs
	plans := []LandingPlan{}
	for _, p := range in.LandingPlans {
		p.Tagline = strings.TrimSpace(p.Tagline)
		features := []string{}
		for _, f := range p.Features {
			if f = strings.TrimSpace(f); f != "" {
				features = append(features, f)
			}
			if len([]rune(f)) > 80 {
				return invalid("cada beneficio de un plan admite 80 caracteres")
			}
		}
		if len(features) > maxPlanFeatures || len([]rune(p.Tagline)) > 80 {
			return invalid(fmt.Sprintf("cada plan admite %d beneficios y una frase de 80 caracteres", maxPlanFeatures))
		}
		p.Features = features
		plans = append(plans, p)
	}
	in.LandingPlans = plans
	return nil
}

// publicPlans planes activos y de pago, con lo que la portada configure para cada uno.
func (s *Service) publicPlans(cfg StoreConfig) ([]PublicPlan, error) {
	plans, err := saas.ListActivePlansView()
	if err != nil {
		return nil, err
	}
	var modules []database.SaasModule
	if err := s.db.Where("implemented = ?", true).Order("sort_order asc, `key` asc").Find(&modules).Error; err != nil {
		return nil, err
	}
	extra := map[uint]LandingPlan{}
	for _, p := range cfg.LandingPlans {
		extra[p.PlanID] = p
	}
	out := []PublicPlan{}
	for _, p := range plans {
		e := extra[p.ID]
		if e.Hidden {
			continue
		}
		view := PublicPlan{ID: p.ID, Name: p.Name, Tagline: e.Tagline, Highlight: e.Highlight, Price: p.Price,
			Documents: p.MonthlyDocumentsLimit, Unlimited: p.IsUnlimitedDocuments, Users: p.MaxUsers, Branches: p.MaxBranches, Products: p.MaxProducts,
			Features: e.Features, Modules: []string{}, Cycles: []PublicCycle{}}
		if view.Tagline == "" {
			view.Tagline = p.Description
		}
		if view.Features == nil {
			view.Features = []string{}
		}
		if p.IsUnlimitedDocuments {
			view.Documents = 0
		}
		included := map[string]bool{}
		for _, key := range p.Modules {
			included[key] = true
		}
		for _, m := range modules {
			if included[m.Key] {
				name, _, _ := strings.Cut(m.Name, " (")
				view.Modules = append(view.Modules, name)
			}
		}
		for _, c := range p.Cycles {
			view.Cycles = append(view.Cycles, PublicCycle{Months: c.Months, Total: c.NetAmount, Gross: c.GrossAmount})
		}
		out = append(out, view)
	}
	return out, nil
}
