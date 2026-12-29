package service

import (
	"sort"
	"strings"
	"time"

	"tukifac/pkg/database"
)

// limaZone día calendario de Perú (sin horario de verano).
var limaZone = time.FixedZone("America/Lima", -5*60*60)

// ReportCount fila de un resumen: etiqueta ("" = sin dato) y cantidad.
type ReportCount struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

type ReportMonth struct {
	Month string `json:"month"` // AAAA-MM
	New   int    `json:"new"`
	Churn int    `json:"churn"`
}

type TenantReport struct {
	From         string        `json:"from"`
	To           string        `json:"to"`
	TotalNew     int           `json:"total_new"`
	TotalChurn   int           `json:"total_churn"`
	Months       []ReportMonth `json:"months"`
	NewBySeller  []ReportCount `json:"new_by_seller"`
	NewByChannel []ReportCount `json:"new_by_channel"`
	ChurnReasons []ReportCount `json:"churn_reasons"`
}

// tally agrupa sin distinguir mayúsculas ni espacios, conservando la primera forma escrita.
type tally struct {
	labels map[string]string
	counts map[string]int
}

func newTally() tally { return tally{labels: map[string]string{}, counts: map[string]int{}} }

func (t tally) add(label string) {
	label = strings.Join(strings.Fields(label), " ")
	key := strings.ToLower(label)
	if _, ok := t.labels[key]; !ok {
		t.labels[key] = label
	}
	t.counts[key]++
}

func (t tally) sorted() []ReportCount {
	out := make([]ReportCount, 0, len(t.counts))
	for key, n := range t.counts {
		out = append(out, ReportCount{Label: t.labels[key], Count: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Label < out[j].Label
	})
	return out
}

// Report resume altas y bajas entre dos meses (AAAA-MM, inclusive). El alta se cuenta por la
// fecha real de inicio de la ficha y, si no hay, por la fecha de creación; la baja, solo cuando
// la ficha tiene fecha de baja.
func (s *TenantService) Report(from, to string) (TenantReport, error) {
	r := TenantReport{From: from, To: to, Months: []ReportMonth{}}
	start, err := time.Parse("2006-01", from)
	if err != nil {
		return r, inputErr("mes inicial no válido")
	}
	end, err := time.Parse("2006-01", to)
	if err != nil || end.Before(start) {
		return r, inputErr("mes final no válido")
	}
	if end.After(start.AddDate(5, 0, 0)) {
		return r, inputErr("el periodo admite hasta 5 años")
	}
	index := map[string]int{}
	for m := start; !m.After(end); m = m.AddDate(0, 1, 0) {
		index[m.Format("2006-01")] = len(r.Months)
		r.Months = append(r.Months, ReportMonth{Month: m.Format("2006-01")})
	}

	var tenants []database.Tenant
	if err := s.db.Select("id", "created_at").Find(&tenants).Error; err != nil {
		return r, err
	}
	var profiles []database.SaasTenantProfile
	if err := s.db.Find(&profiles).Error; err != nil {
		return r, err
	}
	byTenant := make(map[uint]database.SaasTenantProfile, len(profiles))
	for _, p := range profiles {
		byTenant[p.TenantID] = p
	}
	month := func(day string) string {
		if len(day) < 7 {
			return ""
		}
		return day[:7]
	}
	sellers, channels, reasons := newTally(), newTally(), newTally()
	for _, t := range tenants {
		p := byTenant[t.ID]
		started := p.StartDate
		if started == "" {
			started = t.CreatedAt.In(limaZone).Format("2006-01-02")
		}
		if i, ok := index[month(started)]; ok {
			r.Months[i].New++
			r.TotalNew++
			sellers.add(p.Seller)
			channels.add(p.Channel)
		}
		if i, ok := index[month(p.ChurnDate)]; ok {
			r.Months[i].Churn++
			r.TotalChurn++
			reasons.add(p.ChurnReason)
		}
	}
	r.NewBySeller, r.NewByChannel, r.ChurnReasons = sellers.sorted(), channels.sorted(), reasons.sorted()
	return r, nil
}
