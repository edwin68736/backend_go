package service

// Disponibilidad para Tukichef: la carta, el carrito de una mesa y el cobro. El cálculo es el de internal/stockavailability.

import (
	"errors"

	"tukifac/internal/restaurant/committed"
	"tukifac/internal/stockavailability"
	"tukifac/pkg/database"
)

// MenuPresentation: estado de una presentación en la carta.
type MenuPresentation struct {
	PresentationID uint     `json:"presentation_id"`
	Limited        bool     `json:"limited"`
	Sellable       bool     `json:"sellable"`
	Available      *float64 `json:"available"`
	Committed      float64  `json:"committed"`
	HeldBy         []string `json:"held_by,omitempty"`
}

// MenuAvailability: estado de un plato o producto en la carta. Available ya descuenta lo comprometido en comandas.
type MenuAvailability struct {
	ProductID     uint               `json:"product_id"`
	Limited       bool               `json:"limited"`
	Sellable      bool               `json:"sellable"`
	Available     *float64           `json:"available"` // porciones si source = recipe
	Committed     float64            `json:"committed"`
	HeldBy        []string           `json:"held_by,omitempty"`
	Source        string             `json:"source,omitempty"` // stock | recipe | combo
	Limiting      string             `json:"limiting,omitempty"`
	Presentations []MenuPresentation `json:"presentations,omitempty"`
}

// MenuAvailability devuelve el estado de los productos que la carta está mostrando.
func (s *RestaurantService) MenuAvailability(branchID uint, productIDs []uint) ([]MenuAvailability, error) {
	items, err := stockavailability.New(s.db, committed.Source{}).Catalog(productIDs, stockavailability.Options{BranchID: branchID})
	if err != nil {
		return nil, err
	}
	out := make([]MenuAvailability, 0, len(items))
	for _, it := range items {
		row := MenuAvailability{ProductID: it.ProductID, Limited: it.Limited, Sellable: it.Sellable, Available: it.Available,
			Committed: it.Committed, HeldBy: it.HeldBy, Source: it.Source, Limiting: it.Limiting}
		for _, p := range it.Presentations {
			row.Presentations = append(row.Presentations, MenuPresentation{PresentationID: p.PresentationID, Limited: p.Limited,
				Sellable: p.Sellable, Available: p.Available, Committed: p.Committed, HeldBy: p.HeldBy})
		}
		out = append(out, row)
	}
	return out, nil
}

// CartShortage: un faltante, con la frase lista para mostrar.
type CartShortage struct {
	stockavailability.Shortage
	Message string `json:"message"`
}

func cartShortages(list []stockavailability.Shortage) []CartShortage {
	out := make([]CartShortage, len(list))
	for i, s := range list {
		out[i] = CartShortage{Shortage: s, Message: s.Message()}
	}
	return out
}

// CheckCart revisa lo que está por pedirse (items, con la misma forma que se envía al pedir). No escribe ni reserva nada.
//
// forBill = revisión previa al cobro o a la precuenta: lo ya pedido en la mesa más el carrito, contra el saldo real (que es lo que
// exige el cobro). Sin forBill: solo el carrito, contra lo que queda libre tras todas las comandas de la sucursal.
func (s *RestaurantService) CheckCart(branchID, sessionID uint, items []NewOrderItem, forBill bool) ([]CartShortage, error) {
	if branchID == 0 {
		return nil, errors.New("sucursal requerida")
	}
	copied := append([]NewOrderItem(nil), items...) // resolver modifica la línea
	resolved, err := resolveOrderLines(s.db, copied)
	if err != nil {
		return nil, err
	}
	lines := resolved.stock
	var source stockavailability.CommittedSource = committed.Source{}
	if forBill {
		source = nil
		if sessionID > 0 {
			var comandas []database.TenantComanda
			if err := s.db.Where("session_id = ? AND cancelled_at IS NULL AND billed_at IS NULL", sessionID).Find(&comandas).Error; err != nil {
				return nil, err
			}
			for _, c := range comandas {
				if c.ProductID != nil {
					lines = append(lines, stockavailability.Line{ProductID: *c.ProductID, PresentationID: uintValue(c.PresentationID), Quantity: c.Quantity})
				}
			}
		}
	}
	shortages, err := stockavailability.New(s.db, source).Check(lines, stockavailability.Options{BranchID: branchID, SessionID: sessionID})
	if err != nil {
		return nil, err
	}
	return cartShortages(shortages), nil
}
