// Package stockavailability responde «¿cuánto se puede vender de esto, aquí y ahora?». Es el ÚNICO cálculo de disponibilidad: lo
// usan la venta (Tukifac) y el restaurante (Tukichef), cada uno con su propio endpoint y su propia respuesta.
//
// Disponible = saldo de la sucursal − comprometido (lo ya pedido y aún sin cobrar, que aporta una CommittedSource).
// No conoce HTTP, permisos ni pantallas, y no escribe nada: el descuento definitivo y su guardia siguen en el kardex.
package stockavailability

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	invsvc "tukifac/internal/inventory/service"

	"gorm.io/gorm"
)

const epsilon = 0.0005

// Line: algo que se quiere vender o que ya está pedido.
type Line struct {
	ProductID      uint
	PresentationID uint
	SaleUnitID     uint
	Quantity       float64
	// ComboJSON: elección del cliente cuando el producto es un combo.
	ComboJSON string
	// Components: componentes ya resueltos (producto → cantidad total). Si viene, manda sobre ComboJSON.
	Components map[uint]float64
}

// Committed: una línea ya pedida y sin cobrar. SessionID y Label identifican quién la tiene.
type Committed struct {
	Line
	SessionID uint
	Label     string
}

// CommittedSource aporta lo comprometido de una sucursal. La implementa el restaurante (comandas vivas).
type CommittedSource interface {
	Committed(db *gorm.DB, branchID uint) ([]Committed, error)
}

// Kind: qué saldo limita.
type Kind string

const (
	KindProduct      Kind = "product"
	KindPresentation Kind = "presentation"
	KindSupply       Kind = "supply"
	KindSerial       Kind = "serial"
)

// Shortage: un saldo que no alcanza para lo pedido.
type Shortage struct {
	Kind           Kind     `json:"kind"`
	ProductID      uint     `json:"product_id"`
	PresentationID uint     `json:"presentation_id,omitempty"`
	Name           string   `json:"name"`
	Presentation   string   `json:"presentation,omitempty"`
	Unit           string   `json:"unit,omitempty"`
	Required       float64  `json:"required"`
	OnHand         float64  `json:"on_hand"`
	Committed      float64  `json:"committed"`         // comprometido en total
	InSession      float64  `json:"in_session"`        // de eso, lo de la mesa consultada
	Available      float64  `json:"available"`         // lo que todavía se puede agregar
	HeldBy         []string `json:"held_by,omitempty"` // otras mesas o pedidos que lo tienen
	Dishes         []string `json:"dishes,omitempty"`  // platos que usan el insumo
	Lines          []int    `json:"lines"`             // posiciones de lo pedido que lo consumen
}

func formatQty(v float64) string {
	return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64)
}

// Message: frase para el usuario.
func (s Shortage) Message() string {
	var b strings.Builder
	fmt.Fprintf(&b, "«%s»", s.Name)
	if s.Presentation != "" {
		fmt.Fprintf(&b, " (%s)", s.Presentation)
	}
	if s.Kind == KindSupply && len(s.Dishes) > 0 {
		fmt.Fprintf(&b, " (insumo de %s)", strings.Join(s.Dishes, ", "))
	}
	if s.Kind == KindSerial {
		b.WriteString(" (números de serie)")
	}
	fmt.Fprintf(&b, ": pides %s", formatQty(s.Required))
	if s.InSession > 0 {
		fmt.Fprintf(&b, " (ya pedidas en la mesa: %s)", formatQty(s.InSession))
	}
	others := s.Committed - s.InSession
	fmt.Fprintf(&b, ", disponible %s", formatQty(math.Max(s.OnHand-others, 0)))
	if others > epsilon && len(s.HeldBy) > 0 {
		fmt.Fprintf(&b, " (hay %s pedidas sin cobrar en %s; si ya no se van a cobrar, anúlalas en Pedidos)", formatQty(others), listHolders(s.HeldBy))
	}
	return b.String()
}

// maxHolders: cuántos pedidos se nombran en un mensaje; el resto se resume.
const maxHolders = 5

func listHolders(labels []string) string {
	if len(labels) <= maxHolders {
		return strings.Join(labels, ", ")
	}
	return fmt.Sprintf("%s y %d más", strings.Join(labels[:maxHolders], ", "), len(labels)-maxHolders)
}

// InsufficientError: todos los faltantes juntos.
type InsufficientError struct{ Shortages []Shortage }

func (e *InsufficientError) Error() string {
	parts := make([]string, len(e.Shortages))
	for i, s := range e.Shortages {
		parts[i] = s.Message()
	}
	return "stock insuficiente para " + strings.Join(parts, "; ")
}

// Unwrap permite reconocerlo con errors.Is(err, invsvc.ErrInsufficientStock).
func (e *InsufficientError) Unwrap() error { return invsvc.ErrInsufficientStock }

// Options de una consulta.
type Options struct {
	BranchID uint
	// SessionID: mesa que consulta; solo para decir cuánto de lo comprometido es suyo.
	SessionID uint
	// Serials: exigir números de serie disponibles (la venta los consume; el cobro de mesa no).
	Serials bool
}

// Service calcula disponibilidad sobre la BD recibida (puede ser una transacción: no pide otra conexión).
type Service struct {
	db        *gorm.DB
	committed CommittedSource
}

// New: committed nil = comparar contra el saldo real, sin restar nada (cobro de lo ya pedido).
func New(db *gorm.DB, committed CommittedSource) *Service {
	return &Service{db: db, committed: committed}
}

type held struct {
	total, inSession float64
	labels           []string
}

func (s *Service) committedByKey(opts Options) (map[stockKey]held, error) {
	out := map[stockKey]held{}
	if s.committed == nil {
		return out, nil
	}
	rows, err := s.committed.Committed(s.db, opts.BranchID)
	if err != nil || len(rows) == 0 {
		return out, err
	}
	lines := make([]Line, len(rows))
	for i, r := range rows {
		lines[i] = r.Line
	}
	ex, err := s.expand(lines, false)
	if err != nil {
		return nil, err
	}
	for _, n := range ex.needs {
		row := rows[n.line]
		h := out[n.key]
		h.total += n.qty
		if opts.SessionID > 0 && row.SessionID == opts.SessionID {
			h.inSession += n.qty
		} else if row.Label != "" && !contains(h.labels, row.Label) {
			h.labels = append(h.labels, row.Label)
		}
		out[n.key] = h
	}
	return out, nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Check devuelve los faltantes de lo pedido (vacío = alcanza). Las líneas repetidas o que comparten saldo se suman.
func (s *Service) Check(lines []Line, opts Options) ([]Shortage, error) {
	out := []Shortage{}
	if opts.BranchID == 0 || len(lines) == 0 {
		return out, nil
	}
	ex, err := s.expand(lines, opts.Serials)
	if err != nil || len(ex.needs) == 0 {
		return out, err
	}
	required := map[stockKey]float64{}
	refs := map[stockKey][]int{}
	var order []stockKey
	for _, n := range ex.needs {
		if _, seen := required[n.key]; !seen {
			order = append(order, n.key)
		}
		required[n.key] += n.qty
		if l := refs[n.key]; len(l) == 0 || l[len(l)-1] != n.line {
			refs[n.key] = append(l, n.line)
		}
	}
	onHand, err := s.balances(order, opts.BranchID)
	if err != nil {
		return nil, err
	}
	committed, err := s.committedByKey(opts)
	if err != nil {
		return nil, err
	}
	for _, k := range order {
		h := committed[k]
		available := onHand[k] - h.total
		if required[k] <= available+epsilon {
			continue
		}
		sort.Strings(h.labels)
		sh := Shortage{
			Kind: k.kind, ProductID: k.id, Required: round3(required[k]), OnHand: round3(onHand[k]),
			Committed: round3(h.total), InSession: round3(h.inSession), Available: round3(math.Max(available, 0)),
			HeldBy: h.labels, Lines: refs[k],
		}
		if k.kind == KindPresentation {
			pr := ex.presentations[k.id]
			sh.ProductID, sh.PresentationID = pr.ProductID, k.id
			sh.Name, sh.Presentation = ex.productName(pr.ProductID), pr.Name
		} else {
			sh.Name = ex.productName(k.id)
			sh.Unit = ex.products[k.id].Unit
			if k.kind == KindProduct && ex.supplies[k.id] != nil {
				sh.Kind, sh.Dishes = KindSupply, ex.supplies[k.id]
			}
		}
		out = append(out, sh)
	}
	return out, nil
}

// Ensure es Check devolviendo *InsufficientError cuando no alcanza.
func (s *Service) Ensure(lines []Line, opts Options) error {
	shortages, err := s.Check(lines, opts)
	if err != nil {
		return err
	}
	if len(shortages) > 0 {
		return &InsufficientError{Shortages: shortages}
	}
	return nil
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
