package service

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"tukifac/pkg/database"
)

// Exportación de pedidos al formato de carga masiva de Shalom. No se inventa ningún dato: lo que falta o no
// coincide con las listas de la plantilla se informa por pedido y ese pedido no se exporta.

// ShalomPreviewRow cómo quedaría un pedido en el Excel y qué le impide exportarse.
type ShalomPreviewRow struct {
	OrderID       uint   `json:"order_id"`
	OrderNumber   int    `json:"order_number"`
	CustomerName  string `json:"customer_name"`
	RecipientName string `json:"recipient_name"`
	RecipientDoc  string `json:"recipient_doc"`
	Phone         string `json:"phone"`
	Origin        string `json:"origin"`
	Destination   string `json:"destination"`
	// Excluded motivo por el que no es un envío de Shalom por agencia (otro transportista, oficina…).
	Excluded string `json:"excluded"`
	// Problems datos que faltan o no coinciden: se corrigen en el pedido.
	Problems []string `json:"problems"`
	// Sent no vacío = el envío ya salió o ya tiene guía; solo se exporta si se pide expresamente.
	Sent string `json:"sent"`
}

type ShalomPreview struct {
	Rows         []ShalomPreviewRow `json:"rows"`
	Packages     []ShalomPackage    `json:"packages"`
	Declarations []string           `json:"declarations"`
	MaxRows      int                `json:"max_rows"`
}

// ShalomExportRow lo que se elige al exportar, por pedido (el sistema no lo guarda).
type ShalomExportRow struct {
	OrderID     uint   `json:"order_id"`
	Package     string `json:"package"`
	Quantity    int    `json:"quantity"`
	Declaration string `json:"declaration"` // vacía = columna en blanco
	IncludeSent bool   `json:"include_sent"`
}

const maxShalomQuantity = 999

var (
	dniRe    = regexp.MustCompile(`^\d{8}$`)
	rucRe    = regexp.MustCompile(`^\d{11}$`)
	ceRe     = regexp.MustCompile(`^[A-Za-z0-9]{9,12}$`)
	mobileRe = regexp.MustCompile(`^9\d{8}$`)
)

// shalomPhone celular peruano de 9 dígitos, sin espacios, guiones ni prefijo 51.
func shalomPhone(raw string) (string, bool) {
	p := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", ".", "").Replace(strings.TrimSpace(raw))
	p = strings.TrimPrefix(p, "+")
	if len(p) == 11 {
		p = strings.TrimPrefix(p, "51")
	}
	return p, mobileRe.MatchString(p)
}

func validShalomDoc(docType, number string) bool {
	switch docType {
	case "DNI":
		return dniRe.MatchString(number)
	case "RUC":
		return rucRe.MatchString(number)
	case "CE":
		return ceRe.MatchString(number)
	}
	return false
}

// shalomRecipient quien recoge: la otra persona si el pedido la indica (igual que el rótulo), si no el cliente.
func shalomRecipient(o database.EquipOrder, r *ShalomPreviewRow) {
	pickupName, pickupDoc := strings.TrimSpace(o.ContactName), strings.TrimSpace(o.ContactDNI)
	if pickupName != "" || pickupDoc != "" {
		r.RecipientName = pickupName
		docType := o.ContactDocType
		if docType == "" {
			docType = "DNI"
		}
		switch {
		case pickupDoc == "":
			r.Problems = append(r.Problems, "Falta el documento de quien recoge")
		case !validShalomDoc(docType, pickupDoc):
			r.Problems = append(r.Problems, fmt.Sprintf("El %s de quien recoge no es válido (%s)", docType, pickupDoc))
		default:
			r.RecipientDoc = pickupDoc
		}
		return
	}
	r.RecipientName = o.CustomerName
	number := strings.TrimSpace(o.CustomerDocNumber)
	switch {
	case number == "" || o.CustomerDocType == "SIN_DOC":
		r.Problems = append(r.Problems, "Falta el documento del cliente (DNI, RUC o C.E.)")
	case !validShalomDoc(o.CustomerDocType, number):
		r.Problems = append(r.Problems, fmt.Sprintf("El %s del cliente no es válido (%s)", o.CustomerDocType, number))
	default:
		r.RecipientDoc = number
	}
}

// shalomRows arma las filas de los pedidos pedidos, ordenadas por N° de pedido.
func (s *Service) shalomRows(ids []uint) ([]ShalomPreviewRow, *shalomCatalog, error) {
	if len(ids) == 0 {
		return nil, nil, invalid("no seleccionaste ningún pedido")
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) > ShalomMaxRows {
		return nil, nil, invalid("la plantilla de Shalom admite %d pedidos por archivo", ShalomMaxRows)
	}
	cat, err := loadShalomCatalog()
	if err != nil {
		return nil, nil, err
	}

	var orders []database.EquipOrder
	if err := s.db.Where("id IN ?", ids).Find(&orders).Error; err != nil {
		return nil, nil, err
	}
	if len(orders) != len(ids) {
		return nil, nil, invalid("alguno de los pedidos seleccionados ya no existe; recarga la lista")
	}
	var shipments []database.EquipShipment
	if err := s.db.Where("order_id IN ? AND is_current = ?", ids, true).Find(&shipments).Error; err != nil {
		return nil, nil, err
	}
	byOrder := make(map[uint]database.EquipShipment, len(shipments))
	for _, sh := range shipments {
		byOrder[sh.OrderID] = sh
	}
	var carriers []database.EquipCarrier
	if err := s.db.Find(&carriers).Error; err != nil {
		return nil, nil, err
	}
	carrierByID := make(map[uint]database.EquipCarrier, len(carriers))
	for _, c := range carriers {
		carrierByID[c.ID] = c
	}
	var agencyIDs []uint
	for _, sh := range shipments {
		for _, id := range []*uint{sh.OriginAgencyID, sh.DestinationAgencyID} {
			if id != nil {
				agencyIDs = append(agencyIDs, *id)
			}
		}
	}
	for _, c := range carriers {
		if c.DefaultOriginAgencyID != nil {
			agencyIDs = append(agencyIDs, *c.DefaultOriginAgencyID)
		}
	}
	agencies := map[uint]database.EquipCarrierAgency{}
	if len(agencyIDs) > 0 {
		var list []database.EquipCarrierAgency
		if err := s.db.Where("id IN ?", agencyIDs).Find(&list).Error; err != nil {
			return nil, nil, err
		}
		for _, a := range list {
			agencies[a.ID] = a
		}
	}

	sort.Slice(orders, func(i, j int) bool { return orders[i].OrderNumber < orders[j].OrderNumber })
	rows := make([]ShalomPreviewRow, 0, len(orders))
	for _, o := range orders {
		r := ShalomPreviewRow{OrderID: o.ID, OrderNumber: o.OrderNumber, CustomerName: o.CustomerName, Problems: []string{}}
		sh, hasShipment := byOrder[o.ID]
		var carrier database.EquipCarrier
		if hasShipment && sh.CarrierID != nil {
			carrier = carrierByID[*sh.CarrierID]
		}
		switch {
		case o.Status != "registrado":
			r.Excluded = "El pedido no está confirmado"
		case !hasShipment:
			r.Excluded = "El pedido no tiene envío"
		case sh.DeliveryMode == "oficina" || sh.DeliveryMode == "pendiente_recojo":
			r.Excluded = "Se recoge en oficina"
		case carrier.ID == 0:
			r.Excluded = "El envío no tiene transportista"
		case carrier.Code != database.ProviderShalom:
			r.Excluded = "Va por " + carrier.Name + ", no por Shalom"
		}
		if r.Excluded != "" {
			rows = append(rows, r)
			continue
		}

		switch {
		case sh.GuideNumber != "":
			r.Sent = "Ya tiene guía " + sh.GuideNumber
		case sh.ProviderOseID != "":
			r.Sent = "Ya está registrado en Shalom"
		case sh.Status != "" && sh.Status != "pendiente_envio":
			r.Sent = "El envío ya fue despachado"
		}

		shalomRecipient(o, &r)

		if phone, ok := shalomPhone(o.CustomerPhone); ok {
			r.Phone = phone
		} else if strings.TrimSpace(o.CustomerPhone) == "" {
			r.Problems = append(r.Problems, "Falta el celular del cliente")
		} else {
			r.Problems = append(r.Problems, fmt.Sprintf("El celular no tiene 9 dígitos (%s)", strings.TrimSpace(o.CustomerPhone)))
		}

		origin := sh.OriginAgencyID
		if origin == nil {
			origin = carrier.DefaultOriginAgencyID
		}
		if origin == nil || agencies[*origin].Name == "" {
			r.Problems = append(r.Problems, "Falta la agencia de origen: marca una por defecto en Transportistas → Agencias (estrella) o elígela en el pedido")
		} else if name, ok := shalomMatch(cat.origins, agencies[*origin].Name); ok {
			r.Origin = name
		} else {
			r.Problems = append(r.Problems, fmt.Sprintf("La agencia de origen «%s» no está en la lista de Shalom", agencies[*origin].Name))
		}

		var dest database.EquipCarrierAgency
		if sh.DestinationAgencyID != nil {
			dest = agencies[*sh.DestinationAgencyID]
		}
		if dest.Name == "" {
			msg := "Falta elegir la agencia de destino del catálogo"
			if sh.DestinationAgency != "" {
				msg += fmt.Sprintf(" (texto actual: %s)", sh.DestinationAgency)
			}
			r.Problems = append(r.Problems, msg)
		} else if name, ok := shalomMatch(cat.destinations, dest.Name); ok {
			r.Destination = name
		} else {
			r.Problems = append(r.Problems, fmt.Sprintf("La agencia de destino «%s» no está en la lista de Shalom", dest.Name))
		}
		rows = append(rows, r)
	}
	return rows, cat, nil
}

// ShalomExportPreview revisa los pedidos seleccionados antes de generar el archivo.
func (s *Service) ShalomExportPreview(ids []uint) (*ShalomPreview, error) {
	rows, cat, err := s.shalomRows(ids)
	if err != nil {
		return nil, err
	}
	return &ShalomPreview{Rows: rows, Packages: shalomPackages, Declarations: cat.declarations, MaxRows: ShalomMaxRows}, nil
}

// ShalomExport genera el Excel. Todas las filas pedidas deben estar completas: si alguna no, no se genera nada.
func (s *Service) ShalomExport(in []ShalomExportRow) ([]byte, error) {
	ids := make([]uint, len(in))
	chosen := make(map[uint]ShalomExportRow, len(in))
	for i, r := range in {
		if _, dup := chosen[r.OrderID]; dup {
			return nil, invalid("hay un pedido repetido en la exportación")
		}
		ids[i], chosen[r.OrderID] = r.OrderID, r
	}
	rows, cat, err := s.shalomRows(ids)
	if err != nil {
		return nil, err
	}
	var problems []string
	lines := make([]shalomLine, 0, len(rows))
	for _, r := range rows {
		c := chosen[r.OrderID]
		var p []string
		if r.Excluded != "" {
			p = append(p, r.Excluded)
		}
		p = append(p, r.Problems...)
		if r.Sent != "" && !c.IncludeSent {
			p = append(p, r.Sent)
		}
		pkg, ok := shalomPackageByName(c.Package)
		if !ok {
			p = append(p, "Falta elegir el tamaño del paquete")
		}
		if c.Quantity < 1 || c.Quantity > maxShalomQuantity {
			p = append(p, fmt.Sprintf("La cantidad debe estar entre 1 y %d", maxShalomQuantity))
		}
		if c.Declaration != "" && !slices.Contains(cat.declarations, c.Declaration) {
			p = append(p, "La declaración jurada no está en la lista de Shalom")
		}
		if len(p) > 0 {
			problems = append(problems, fmt.Sprintf("Pedido N° %d: %s", r.OrderNumber, strings.Join(p, "; ")))
			continue
		}
		lines = append(lines, shalomLine{
			recipientDoc: r.RecipientDoc, phone: r.Phone, origin: r.Origin, destination: r.Destination,
			pkg: pkg, quantity: c.Quantity, declaration: c.Declaration,
		})
	}
	if len(problems) > 0 {
		return nil, invalid("%s", strings.Join(problems, ". "))
	}
	return buildShalomXLSX(lines)
}
