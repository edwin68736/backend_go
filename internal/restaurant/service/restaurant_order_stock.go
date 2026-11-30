package service

// Stock del restaurante: qué consume un pedido y qué se informa cuando no alcanza. El cálculo es el de internal/stockavailability;
// la comanda viva es la reserva (internal/restaurant/committed), así que no se guarda nada aparte.
//
// Antes solo se validaba el producto simple y solo contra la misma mesa: los combos, las recetas en «bloquear», lo pedido en otras
// mesas y dos mozos a la vez pasaban a cocina y fallaban recién al cobrar, con la comida ya preparada.

import (
	"errors"

	invsvc "tukifac/internal/inventory/service"
	"tukifac/internal/stockavailability"
	"tukifac/pkg/database"

	"gorm.io/gorm"
)

type orderLines struct {
	products []*database.TenantProduct
	combos   [][]comboComponentDraft
	stock    []stockavailability.Line // misma posición que los ítems pedidos
}

// resolveOrderLines resuelve cada ítem contra el catálogo (modifica el ítem: precio, presentación, nombre) y arma lo que consume.
func resolveOrderLines(db *gorm.DB, items []NewOrderItem) (orderLines, error) {
	out := orderLines{
		products: make([]*database.TenantProduct, len(items)),
		combos:   make([][]comboComponentDraft, len(items)),
		stock:    make([]stockavailability.Line, len(items)),
	}
	for i := range items {
		item := &items[i]
		product, err := resolveRestaurantOrderItem(db, item)
		if err != nil {
			return out, err
		}
		drafts, err := resolveComboOrderItem(db, item, product)
		if err != nil {
			return out, err
		}
		out.products[i], out.combos[i] = product, drafts
		if item.ProductID == nil || *item.ProductID == 0 {
			continue // producto manual: no tiene stock
		}
		line := stockavailability.Line{ProductID: *item.ProductID, PresentationID: uintValue(item.PresentationID), Quantity: item.Quantity}
		if len(drafts) > 0 {
			line.Components = make(map[uint]float64, len(drafts))
			for _, d := range drafts {
				line.Components[d.ProductID] += item.Quantity * d.Quantity
			}
		}
		out.stock[i] = line
	}
	return out, nil
}

// explainShortage: cuando el cobro falla por stock, el kardex solo nombra el primer saldo que no alcanzó. Se vuelve a calcular todo
// lo cobrado contra el saldo real para decir todos los faltantes de una vez. No cambia el resultado: solo el mensaje.
func explainShortage(db *gorm.DB, branchID uint, comandas []database.TenantComanda, cause error) error {
	if !errors.Is(cause, invsvc.ErrInsufficientStock) {
		return cause
	}
	lines := make([]stockavailability.Line, 0, len(comandas))
	for _, c := range comandas {
		if c.ProductID != nil {
			lines = append(lines, stockavailability.Line{ProductID: *c.ProductID, PresentationID: uintValue(c.PresentationID), Quantity: c.Quantity})
		}
	}
	shortages, err := stockavailability.New(db, nil).Check(lines, stockavailability.Options{BranchID: branchID})
	if err != nil || len(shortages) == 0 {
		return cause
	}
	return &stockavailability.InsufficientError{Shortages: shortages}
}
