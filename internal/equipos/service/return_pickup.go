package service

import (
	"strings"

	"tukifac/pkg/database"
)

// PickupPerson datos de la persona que recoge un retorno. Todo es opcional, pero si se indica el documento o el
// teléfono, el nombre es obligatorio (un documento sin nombre no identifica a nadie).
type PickupPerson struct {
	Name    string `json:"name"`
	DocType string `json:"doc_type"` // DNI | CE | PAS
	Doc     string `json:"doc"`
	Phone   string `json:"phone"`
}

func (p PickupPerson) empty() bool { return p.Name == "" && p.Doc == "" && p.Phone == "" }

// normalize recorta, valida y devuelve la persona lista para guardar (o vacía si no se indicó nada).
func (p PickupPerson) normalize() (PickupPerson, error) {
	p.Name = strings.Join(strings.Fields(p.Name), " ")
	p.Doc = strings.ToUpper(strings.TrimSpace(p.Doc))
	p.Phone = strings.TrimSpace(p.Phone)
	p.DocType = strings.ToUpper(strings.TrimSpace(p.DocType))
	if p.empty() {
		return PickupPerson{}, nil
	}
	if p.Name == "" {
		return PickupPerson{}, invalid("indica el nombre de la persona que recoge")
	}
	if len([]rune(p.Name)) > 200 {
		return PickupPerson{}, invalid("el nombre de quien recoge es demasiado largo (máximo 200 caracteres)")
	}
	if p.Doc == "" {
		p.DocType = ""
	} else {
		if p.DocType == "" {
			p.DocType = "DNI"
		}
		switch p.DocType {
		case "DNI":
			if len(p.Doc) != 8 || !onlyDigits(p.Doc) {
				return PickupPerson{}, invalid("el DNI de quien recoge debe tener 8 dígitos")
			}
		case "CE", "PAS":
			if len(p.Doc) < 6 || len(p.Doc) > 15 || !alnum(p.Doc) {
				return PickupPerson{}, invalid("el documento de quien recoge debe tener entre 6 y 15 letras o números")
			}
		default:
			return PickupPerson{}, invalid("tipo de documento inválido (DNI, CE o PAS)")
		}
	}
	if p.Phone != "" {
		digits := 0
		for _, r := range p.Phone {
			switch {
			case r >= '0' && r <= '9':
				digits++
			case r == '+' || r == ' ' || r == '-' || r == '(' || r == ')':
			default:
				return PickupPerson{}, invalid("el teléfono de quien recoge solo puede tener números, espacios, + y -")
			}
		}
		if digits < 6 || digits > 15 || len(p.Phone) > 20 {
			return PickupPerson{}, invalid("el teléfono de quien recoge debe tener entre 6 y 15 dígitos")
		}
	}
	return p, nil
}

func alnum(s string) bool {
	for _, r := range s {
		if !(r >= '0' && r <= '9') && !(r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return s != ""
}

// SetReturnPickup registra o corrige la persona que recoge el retorno sin tocar el resto del flujo (estado, stock, guía).
// Vacío = quitar a la persona. Un retorno anulado ya no se modifica.
func (s *Service) SetReturnPickup(id uint, in PickupPerson) (*ReturnView, error) {
	p, err := in.normalize()
	if err != nil {
		return nil, err
	}
	var r database.EquipReturn
	if found, err := findOne(s.db, &r, "id = ?", id); err != nil {
		return nil, err
	} else if !found {
		return nil, invalid("retorno no encontrado")
	}
	if r.Status == "anulado" {
		return nil, invalid("el retorno está anulado y no se puede modificar")
	}
	if err := s.db.Model(&database.EquipReturn{}).Where("id = ?", id).Updates(map[string]any{
		"pickup_name": p.Name, "pickup_doc_type": p.DocType, "pickup_doc": p.Doc, "pickup_phone": p.Phone,
	}).Error; err != nil {
		return nil, err
	}
	return s.getReturnView(id)
}
