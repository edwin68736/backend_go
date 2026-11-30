package stockavailability

import (
	"sort"
	"strings"

	"tukifac/internal/catalog/combos"
	recipesvc "tukifac/internal/recipes/service"
	"tukifac/pkg/database"
	"tukifac/pkg/saleunit"
)

// Expansión de lo pedido a lo que realmente sale del almacén. Debe seguir las mismas reglas que el descuento de la venta
// (sales/service) y del cobro de mesa (restaurant/service).

type stockKey struct {
	kind Kind // product | presentation | serial
	id   uint
}

type need struct {
	line int
	key  stockKey
	qty  float64
}

type expansion struct {
	needs         []need
	products      map[uint]database.TenantProduct
	presentations map[uint]database.TenantProductPresentation
	supplies      map[uint][]string // insumo → platos que lo usan
}

func (e *expansion) productName(id uint) string {
	if p, ok := e.products[id]; ok {
		return p.Name
	}
	return "producto"
}

// atom: una línea ya sin combos.
type atom struct {
	line           int
	productID      uint
	presentationID uint
	saleUnitID     uint
	quantity       float64
	component      bool
}

func (s *Service) loadProducts(e *expansion, ids []uint) error {
	missing := make([]uint, 0, len(ids))
	for _, id := range ids {
		if _, ok := e.products[id]; !ok && id > 0 {
			missing = append(missing, id)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	var rows []database.TenantProduct
	if err := s.db.Where("id IN ?", missing).Find(&rows).Error; err != nil {
		return err
	}
	for _, p := range rows {
		e.products[p.ID] = p
	}
	return nil
}

func (s *Service) expand(lines []Line, serials bool) (*expansion, error) {
	e := &expansion{
		products:      map[uint]database.TenantProduct{},
		presentations: map[uint]database.TenantProductPresentation{},
		supplies:      map[uint][]string{},
	}
	ids := make([]uint, 0, len(lines))
	for _, l := range lines {
		ids = append(ids, l.ProductID)
	}
	if err := s.loadProducts(e, ids); err != nil {
		return nil, err
	}

	var atoms []atom
	var componentIDs, presentationIDs []uint
	for i, l := range lines {
		p, ok := e.products[l.ProductID]
		if !ok || l.Quantity <= 0 {
			continue
		}
		if p.HasCombo {
			components := l.Components
			if components == nil {
				res, err := combos.Resolve(s.db, p, l.ComboJSON, 0)
				if err != nil || res == nil {
					continue // la elección inválida la rechaza la operación, con su propio mensaje
				}
				components = res.StockMovements(l.Quantity)
			}
			sorted := make([]uint, 0, len(components))
			for id := range components {
				sorted = append(sorted, id)
			}
			sort.Slice(sorted, func(a, b int) bool { return sorted[a] < sorted[b] })
			for _, id := range sorted {
				atoms = append(atoms, atom{line: i, productID: id, quantity: components[id], component: true})
				componentIDs = append(componentIDs, id)
			}
			continue
		}
		atoms = append(atoms, atom{line: i, productID: l.ProductID, presentationID: l.PresentationID, saleUnitID: l.SaleUnitID, quantity: l.Quantity})
		if l.PresentationID > 0 {
			presentationIDs = append(presentationIDs, l.PresentationID)
		}
	}
	if err := s.loadProducts(e, componentIDs); err != nil {
		return nil, err
	}
	if len(presentationIDs) > 0 {
		var rows []database.TenantProductPresentation
		if err := s.db.Where("id IN ?", presentationIDs).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			e.presentations[r.ID] = r
		}
	}

	// Cantidad en unidad base (la que descuenta el kardex).
	for i := range atoms {
		a := &atoms[i]
		if a.saleUnitID == 0 || a.presentationID > 0 {
			continue
		}
		id := a.saleUnitID
		res, err := saleunit.ResolveForLine(s.db, a.productID, &id, a.quantity)
		if err != nil {
			return nil, err
		}
		a.quantity = res.BaseQuantity
	}

	// Recetas: con el descuento encendido el plato no sale de su propio stock sino de sus insumos.
	active, block, err := recipesvc.ConsumptionPolicy(s.db)
	if err != nil {
		return nil, err
	}
	var plan *recipesvc.Plan
	if active {
		demands := make([]recipesvc.Demand, len(atoms))
		for i, a := range atoms {
			demands[i] = recipesvc.Demand{Line: i, ProductID: a.productID, PresentationID: a.presentationID, Quantity: a.quantity, Component: a.component}
		}
		if plan, err = recipesvc.PlanConsumption(s.db, block, demands); err != nil {
			return nil, err
		}
	}
	required, dishes := plan.Requirements()

	var supplyIDs []uint
	for i, a := range atoms {
		p, ok := e.products[a.productID]
		if !ok {
			continue
		}
		if plan.HasRecipe(a.productID, a.presentationID) {
			if !block {
				continue // política «permitir»: el insumo puede quedar en negativo
			}
			supplies := make([]uint, 0, len(required[i]))
			for id := range required[i] {
				supplies = append(supplies, id)
			}
			sort.Slice(supplies, func(x, y int) bool { return supplies[x] < supplies[y] })
			for _, id := range supplies {
				e.needs = append(e.needs, need{line: a.line, key: stockKey{KindProduct, id}, qty: required[i][id]})
				e.supplies[id] = dishes[id]
				supplyIDs = append(supplyIDs, id)
			}
			continue
		}
		if strings.EqualFold(strings.TrimSpace(p.Type), "service") {
			continue
		}
		if p.ManageStock {
			key := stockKey{KindProduct, a.productID}
			if p.HasVariants && a.presentationID > 0 {
				key = stockKey{KindPresentation, a.presentationID}
			}
			e.needs = append(e.needs, need{line: a.line, key: key, qty: a.quantity})
		}
		if serials && p.ManageSeries {
			e.needs = append(e.needs, need{line: a.line, key: stockKey{KindSerial, a.productID}, qty: a.quantity})
		}
	}
	// Los insumos suelen estar fuera de la carta: se cargan para poder nombrarlos.
	if err := s.loadProducts(e, supplyIDs); err != nil {
		return nil, err
	}
	return e, nil
}

// balances: saldo de la sucursal por clave. Sin fila = 0. Con filas repetidas manda la de menor id, que es la que mueve el kardex.
func (s *Service) balances(keys []stockKey, branchID uint) (map[stockKey]float64, error) {
	byKind := map[Kind][]uint{}
	for _, k := range keys {
		byKind[k.kind] = append(byKind[k.kind], k.id)
	}
	out := map[stockKey]float64{}
	type row struct {
		EntityID uint
		Quantity float64
	}
	read := func(kind Kind, table, column string) error {
		if len(byKind[kind]) == 0 {
			return nil
		}
		var rows []row
		if err := s.db.Table(table).Select(column+" AS entity_id, quantity").
			Where(column+" IN ? AND branch_id = ?", byKind[kind], branchID).Order("id").Scan(&rows).Error; err != nil {
			return err
		}
		for _, r := range rows {
			k := stockKey{kind, r.EntityID}
			if _, seen := out[k]; !seen {
				out[k] = r.Quantity
			}
		}
		return nil
	}
	if err := read(KindProduct, "tenant_product_stocks", "product_id"); err != nil {
		return nil, err
	}
	if err := read(KindPresentation, "tenant_product_presentation_stocks", "presentation_id"); err != nil {
		return nil, err
	}
	if ids := byKind[KindSerial]; len(ids) > 0 {
		var rows []row
		if err := s.db.Model(&database.TenantProductSerial{}).Select("product_id AS entity_id, COUNT(*) AS quantity").
			Where("product_id IN ? AND branch_id = ? AND status = ?", ids, branchID, "available").
			Group("product_id").Scan(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			out[stockKey{KindSerial, r.EntityID}] = r.Quantity
		}
	}
	return out, nil
}
