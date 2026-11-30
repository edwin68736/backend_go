package service

// Disponibilidad para Tukifac: las pantallas de venta, nota de venta y cotización. El cálculo es el de internal/stockavailability.

import (
	"errors"

	"tukifac/internal/restaurant/committed"
	"tukifac/internal/stockavailability"
)

// SalePresentation: estado de una presentación.
type SalePresentation struct {
	PresentationID uint     `json:"presentation_id"`
	Limited        bool     `json:"limited"`
	Sellable       bool     `json:"sellable"`
	Available      *float64 `json:"available"`
}

// SaleAvailability: estado de un producto en las pantallas de venta. Available está en unidad base: con unidades de venta se divide
// entre el factor.
type SaleAvailability struct {
	ProductID     uint               `json:"product_id"`
	Limited       bool               `json:"limited"`
	Sellable      bool               `json:"sellable"`
	Available     *float64           `json:"available"`
	Committed     float64            `json:"committed"`
	HeldBy        []string           `json:"held_by,omitempty"`
	Source        string             `json:"source,omitempty"` // stock | recipe | serial | combo
	Presentations []SalePresentation `json:"presentations,omitempty"`
}

// Availability devuelve el estado de los productos pedidos en la sucursal, descontando lo comprometido en el restaurante.
func (s *SaleService) Availability(branchID uint, productIDs []uint) ([]SaleAvailability, error) {
	items, err := stockavailability.New(s.db, committed.Source{}).Catalog(productIDs,
		stockavailability.Options{BranchID: branchID, Serials: true})
	if err != nil {
		return nil, err
	}
	out := make([]SaleAvailability, 0, len(items))
	for _, it := range items {
		row := SaleAvailability{ProductID: it.ProductID, Limited: it.Limited, Sellable: it.Sellable, Available: it.Available,
			Committed: it.Committed, HeldBy: it.HeldBy, Source: it.Source}
		for _, p := range it.Presentations {
			row.Presentations = append(row.Presentations, SalePresentation{PresentationID: p.PresentationID, Limited: p.Limited,
				Sellable: p.Sellable, Available: p.Available})
		}
		out = append(out, row)
	}
	return out, nil
}

// CartLine: una línea de la venta que se está armando.
type CartLine struct {
	ProductID      uint    `json:"product_id"`
	PresentationID uint    `json:"presentation_id"`
	SaleUnitID     uint    `json:"sale_unit_id"`
	Quantity       float64 `json:"quantity"`
	ComboJSON      string  `json:"combo_json"`
}

// SaleShortage: un faltante con la frase lista para mostrar. Lines son posiciones de las líneas enviadas.
type SaleShortage struct {
	stockavailability.Shortage
	Message string `json:"message"`
}

// CheckCart revisa un carrito completo. No escribe ni reserva nada.
func (s *SaleService) CheckCart(branchID uint, cart []CartLine) ([]SaleShortage, error) {
	if branchID == 0 {
		return nil, errors.New("sucursal requerida")
	}
	lines := make([]stockavailability.Line, len(cart))
	for i, c := range cart {
		lines[i] = stockavailability.Line{ProductID: c.ProductID, PresentationID: c.PresentationID, SaleUnitID: c.SaleUnitID,
			Quantity: c.Quantity, ComboJSON: c.ComboJSON}
	}
	list, err := stockavailability.New(s.db, committed.Source{}).Check(lines, stockavailability.Options{BranchID: branchID, Serials: true})
	if err != nil {
		return nil, err
	}
	out := make([]SaleShortage, len(list))
	for i, sh := range list {
		out[i] = SaleShortage{Shortage: sh, Message: sh.Message()}
	}
	return out, nil
}
