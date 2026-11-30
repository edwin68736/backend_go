package stockavailability

import (
	"math"
	"sort"

	"tukifac/internal/catalog/combos"
	"tukifac/pkg/database"
)

// Disponibilidad de los productos que una pantalla de venta está mostrando.

// Item: estado de un producto. Limited=false significa que no tiene tope (sin control de stock, servicio, receta en «permitir»).
type Item struct {
	ProductID uint
	Limited   bool
	Sellable  bool
	// Available: en unidad base (porciones si es de receta). nil = sin tope o no se puede expresar como número (combo).
	Available     *float64
	Committed     float64
	HeldBy        []string
	Source        string // stock | recipe | serial | combo
	Limiting      string // insumo que limita (receta)
	Presentations []Presentation
}

// Presentation: estado de una presentación.
type Presentation struct {
	PresentationID uint
	Limited        bool
	Sellable       bool
	Available      *float64
	Committed      float64
	HeldBy         []string
}

type unitState struct {
	limited   bool
	available float64
	committed float64
	heldBy    []string
	source    string
	limiting  string
}

func (u unitState) sellable() bool {
	if !u.limited {
		return true
	}
	if u.source == "recipe" {
		return u.available >= 1
	}
	return u.available > epsilon
}

func (u unitState) value() *float64 {
	if !u.limited {
		return nil
	}
	v := u.available
	return &v
}

// unitStates calcula, para una unidad de cada línea, cuántas se pueden vender todavía.
func (s *Service) unitStates(lines []Line, opts Options, committed map[stockKey]held) ([]unitState, error) {
	out := make([]unitState, len(lines))
	ex, err := s.expand(lines, opts.Serials)
	if err != nil {
		return nil, err
	}
	keys := make([]stockKey, 0, len(ex.needs))
	for _, n := range ex.needs {
		keys = append(keys, n.key)
	}
	onHand, err := s.balances(keys, opts.BranchID)
	if err != nil {
		return nil, err
	}
	for _, n := range ex.needs {
		h := committed[n.key]
		left := math.Max(onHand[n.key]-h.total, 0)
		source, limiting := "stock", ""
		switch {
		case n.key.kind == KindProduct && ex.supplies[n.key.id] != nil:
			source, limiting = "recipe", ex.productName(n.key.id)
			left = math.Floor(left/n.qty + 1e-9)
		case n.key.kind == KindSerial:
			source = "serial"
			left = math.Floor(left/n.qty + 1e-9)
		default:
			left = round3(left / n.qty)
		}
		u := &out[n.line]
		if !u.limited || left < u.available {
			*u = unitState{limited: true, available: left, source: source, limiting: limiting, committed: round3(h.total), heldBy: h.labels}
		}
	}
	return out, nil
}

type comboCatalog struct {
	groups []database.TenantComboGroup
	items  map[uint][]combos.CatalogItem
}

// Catalog devuelve el estado de cada producto pedido en la sucursal.
func (s *Service) Catalog(productIDs []uint, opts Options) ([]Item, error) {
	out := []Item{}
	if opts.BranchID == 0 || len(productIDs) == 0 {
		return out, nil
	}
	var products []database.TenantProduct
	if err := s.db.Where("id IN ?", productIDs).Order("id").Find(&products).Error; err != nil {
		return nil, err
	}
	var variantIDs []uint
	for _, p := range products {
		if p.HasVariants {
			variantIDs = append(variantIDs, p.ID)
		}
	}
	presentations := map[uint][]uint{}
	if len(variantIDs) > 0 {
		var rows []database.TenantProductPresentation
		if err := s.db.Where("product_id IN ? AND active = ?", variantIDs, true).Order("sort_order, id").Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			presentations[r.ProductID] = append(presentations[r.ProductID], r.ID)
		}
	}

	// Una línea de una unidad por producto o presentación; los componentes de combo se consultan junto con el resto.
	comboByID := map[uint]comboCatalog{}
	var lines []Line
	index := map[[2]uint]int{}
	add := func(productID, presentationID uint) {
		k := [2]uint{productID, presentationID}
		if _, ok := index[k]; ok {
			return
		}
		index[k] = len(lines)
		lines = append(lines, Line{ProductID: productID, PresentationID: presentationID, Quantity: 1})
	}
	for _, p := range products {
		switch {
		case p.HasCombo:
			groups, items, err := combos.LoadCatalog(s.db, p.ID)
			if err != nil {
				return nil, err
			}
			comboByID[p.ID] = comboCatalog{groups, items}
			for _, g := range groups {
				for _, it := range items[g.ID] {
					add(it.Item.ProductID, 0)
				}
			}
		case len(presentations[p.ID]) > 0:
			for _, pr := range presentations[p.ID] {
				add(p.ID, pr)
			}
		default:
			add(p.ID, 0)
		}
	}

	committed, err := s.committedByKey(opts)
	if err != nil {
		return nil, err
	}
	states, err := s.unitStates(lines, opts, committed)
	if err != nil {
		return nil, err
	}
	state := func(productID, presentationID uint) unitState {
		return states[index[[2]uint{productID, presentationID}]]
	}

	for _, p := range products {
		var item Item
		switch {
		case p.HasCombo:
			item = comboItem(comboByID[p.ID], state)
		case len(presentations[p.ID]) > 0:
			item = variantItem(p.ID, presentations[p.ID], state)
		default:
			u := state(p.ID, 0)
			item = Item{Limited: u.limited, Sellable: u.sellable(), Available: u.value(), Source: u.source, Limiting: u.limiting,
				Committed: u.committed, HeldBy: u.heldBy}
		}
		item.ProductID = p.ID
		sort.Strings(item.HeldBy)
		out = append(out, item)
	}
	return out, nil
}

// comboItem: un combo se puede vender si cada grupo tiene las opciones que exige con stock para su cantidad.
func comboItem(c comboCatalog, state func(productID, presentationID uint) unitState) Item {
	item := Item{Sellable: true, Source: "combo"}
	for _, g := range c.groups {
		options := c.items[g.ID]
		ok := 0
		for _, it := range options {
			u := state(it.Item.ProductID, 0)
			qty := it.Item.DefaultQuantity
			if qty <= 0 {
				qty = 1
			}
			if u.limited {
				item.Limited = true
			}
			if !u.limited || u.available+epsilon >= qty {
				ok++
			}
		}
		required := 1
		switch g.SelectionType {
		case database.ComboSelectionFixed:
			required = len(options)
		case database.ComboSelectionMultiple:
			required = g.MinSelect
		}
		if ok < required {
			item.Sellable = false
		}
	}
	return item
}

// variantItem: se puede vender si alguna presentación tiene; el total solo se informa si todas tienen tope.
func variantItem(productID uint, ids []uint, state func(productID, presentationID uint) unitState) Item {
	var item Item
	total, allLimited := 0.0, true
	for _, id := range ids {
		u := state(productID, id)
		item.Presentations = append(item.Presentations, Presentation{
			PresentationID: id, Limited: u.limited, Sellable: u.sellable(), Available: u.value(), Committed: u.committed, HeldBy: u.heldBy,
		})
		item.Sellable = item.Sellable || u.sellable()
		if !u.limited {
			allLimited = false
			continue
		}
		item.Limited, item.Source = true, u.source
		total += u.available
		item.Committed += u.committed
	}
	if item.Limited && allLimited {
		v := round3(total)
		item.Available = &v
	}
	return item
}
