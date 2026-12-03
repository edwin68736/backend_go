package service

import (
	"errors"
	"fmt"
	"strings"

	"tukifac/pkg/database"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// AddressInput dirección que llega del formulario o del API. ID 0 = nueva.
type AddressInput struct {
	ID        uint
	Label     string
	Address   string
	Ubigeo    string
	Country   string
	IsPrimary bool
}

// ErrAddressNotFound la dirección no existe o no es de ese contacto.
var ErrAddressNotFound = errors.New("dirección no encontrada")

func normalizeAddressInput(db *gorm.DB, in AddressInput) (AddressInput, error) {
	in.Label = strings.TrimSpace(in.Label)
	in.Address, in.Ubigeo = database.NormalizeTenantContactAddressUbigeo(in.Address, in.Ubigeo)
	in.Country = NormalizeCountry(in.Country)
	if len([]rune(in.Label)) > 60 {
		return in, errors.New("la etiqueta de la dirección admite hasta 60 caracteres")
	}
	if len([]rune(in.Address)) > 255 {
		return in, errors.New("la dirección admite hasta 255 caracteres")
	}
	if in.Ubigeo != "" {
		if len(in.Ubigeo) != 6 {
			return in, errors.New("el ubigeo debe tener 6 dígitos")
		}
		for _, r := range in.Ubigeo {
			if r < '0' || r > '9' {
				return in, errors.New("el ubigeo debe tener 6 dígitos")
			}
		}
	}
	if in.Address == "" && in.Ubigeo == "" {
		return in, errors.New("la dirección está vacía")
	}
	if in.Ubigeo != "" && !ubigeoInCatalog(db, in.Ubigeo) {
		return in, fmt.Errorf("el ubigeo %s no existe en el catálogo de distritos", in.Ubigeo)
	}
	return in, nil
}

// ubigeoInCatalog dice si el distrito existe en el catálogo. Un ubigeo inexistente hace abortar la emisión del comprobante («ubigeo
// no encontrado»), así que se rechaza al guardar la dirección y no al vender. Si el catálogo no está cargado (BD sin sembrar) no se
// puede afirmar nada y se acepta.
func ubigeoInCatalog(db *gorm.DB, ubigeo string) bool {
	if db == nil || !db.Migrator().HasTable(&database.UbiDistrito{}) {
		return true
	}
	var total int64
	if err := db.Model(&database.UbiDistrito{}).Limit(1).Count(&total).Error; err != nil || total == 0 {
		return true
	}
	var n int64
	if err := db.Model(&database.UbiDistrito{}).Where("id = ?", ubigeo).Count(&n).Error; err != nil {
		return true
	}
	return n > 0
}

// ListAddresses direcciones activas del contacto, la principal primero. Si el contacto aún no tiene filas pero sí dirección en sus
// columnas (escritor antiguo, BD recién migrada) devuelve esa dirección como principal virtual (ID 0), para que ningún cliente
// con dirección aparezca sin ella.
func (s *ContactService) ListAddresses(contactID uint) ([]database.TenantContactAddress, error) {
	return listContactAddresses(s.db, contactID)
}

func listContactAddresses(db *gorm.DB, contactID uint) ([]database.TenantContactAddress, error) {
	var rows []database.TenantContactAddress
	// Si la consulta falla (tenant que aún no recibió V202) no se rompe la ficha del contacto: se cae a la dirección del espejo.
	if err := db.Where("contact_id = ?", contactID).Order("is_primary DESC, id ASC").Find(&rows).Error; err == nil && len(rows) > 0 {
		return rows, nil
	}
	rows = nil
	var c database.TenantContact
	if err := db.Unscoped().Select("id", "address", "ubigeo", "country").First(&c, contactID).Error; err != nil {
		return rows, nil
	}
	if strings.TrimSpace(c.Address) == "" && strings.TrimSpace(c.Ubigeo) == "" {
		return rows, nil
	}
	return []database.TenantContactAddress{{ContactID: contactID, Label: database.ContactPrimaryLabel, Address: strings.TrimSpace(c.Address),
		Ubigeo: strings.TrimSpace(c.Ubigeo), Country: c.Country, IsPrimary: true}}, nil
}

// lockContact bloquea la fila del contacto durante la edición de sus direcciones (serializa dos ediciones a la vez).
func lockContact(tx *gorm.DB, contactID uint) error {
	var c database.TenantContact
	if err := tx.Unscoped().Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").First(&c, contactID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return gorm.ErrRecordNotFound
		}
		return err
	}
	return nil
}

func countActiveAddresses(tx *gorm.DB, contactID uint) (int64, error) {
	var n int64
	err := tx.Model(&database.TenantContactAddress{}).Where("contact_id = ?", contactID).Count(&n).Error
	return n, err
}

// syncContactAddresses reemplaza TODAS las direcciones del contacto por las recibidas: las que traen ID se actualizan, las que no
// se crean y las activas que no vienen se eliminan (borrado lógico). Exactamente una queda como principal: la primera marcada, o
// la primera de la lista si ninguna lo está. Una lista vacía deja al contacto sin direcciones. Deja el espejo sincronizado.
func syncContactAddresses(tx *gorm.DB, contactID uint, inputs []AddressInput) error {
	clean := make([]AddressInput, 0, len(inputs))
	for i, in := range inputs {
		if strings.TrimSpace(in.Address) == "" && strings.TrimSpace(in.Ubigeo) == "" {
			continue // fila en blanco del formulario
		}
		n, err := normalizeAddressInput(tx, in)
		if err != nil {
			return fmt.Errorf("dirección %d: %w", i+1, err)
		}
		clean = append(clean, n)
	}
	if len(clean) > database.MaxContactAddresses {
		return fmt.Errorf("un contacto admite hasta %d direcciones", database.MaxContactAddresses)
	}
	var existing []database.TenantContactAddress
	if err := tx.Where("contact_id = ?", contactID).Find(&existing).Error; err != nil {
		return err
	}
	byID := make(map[uint]database.TenantContactAddress, len(existing))
	for _, e := range existing {
		byID[e.ID] = e
	}
	// Libera el lugar de la principal antes de escribir (el índice único admite una sola).
	if err := tx.Model(&database.TenantContactAddress{}).Where("contact_id = ?", contactID).
		UpdateColumns(map[string]interface{}{"is_primary": false, "primary_flag": nil}).Error; err != nil {
		return err
	}
	keep := make(map[uint]bool, len(clean))
	ids := make([]uint, len(clean))
	primary := -1
	for i, in := range clean {
		if in.IsPrimary && primary < 0 {
			primary = i
		}
		label := in.Label
		if in.ID != 0 {
			if _, ok := byID[in.ID]; !ok {
				return ErrAddressNotFound
			}
			if keep[in.ID] {
				return errors.New("la misma dirección está repetida en la lista")
			}
			if err := tx.Model(&database.TenantContactAddress{}).Where("id = ?", in.ID).
				UpdateColumns(map[string]interface{}{"label": label, "address": in.Address, "ubigeo": in.Ubigeo, "country": in.Country}).Error; err != nil {
				return err
			}
			keep[in.ID], ids[i] = true, in.ID
			continue
		}
		row := database.TenantContactAddress{ContactID: contactID, Label: label, Address: in.Address, Ubigeo: in.Ubigeo, Country: in.Country}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		keep[row.ID], ids[i] = true, row.ID
	}
	for _, e := range existing {
		if !keep[e.ID] {
			if err := tx.Delete(&database.TenantContactAddress{}, e.ID).Error; err != nil {
				return err
			}
		}
	}
	if len(clean) > 0 {
		if primary < 0 {
			primary = 0
		}
		if err := tx.Model(&database.TenantContactAddress{}).Where("id = ?", ids[primary]).
			UpdateColumns(map[string]interface{}{"is_primary": true, "primary_flag": int8(1)}).Error; err != nil {
			return err
		}
	}
	return database.RefreshContactAddressMirror(tx, contactID)
}

// AddAddress agrega una dirección; si es la primera, o viene marcada, queda como principal.
func (s *ContactService) AddAddress(contactID uint, in AddressInput) (*database.TenantContactAddress, error) {
	n, err := normalizeAddressInput(s.db, in)
	if err != nil {
		return nil, err
	}
	var out database.TenantContactAddress
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if err := lockContact(tx, contactID); err != nil {
			return err
		}
		total, err := countActiveAddresses(tx, contactID)
		if err != nil {
			return err
		}
		if total >= database.MaxContactAddresses {
			return fmt.Errorf("un contacto admite hasta %d direcciones", database.MaxContactAddresses)
		}
		makePrimary := n.IsPrimary || total == 0
		if makePrimary {
			if err := tx.Model(&database.TenantContactAddress{}).Where("contact_id = ?", contactID).
				UpdateColumns(map[string]interface{}{"is_primary": false, "primary_flag": nil}).Error; err != nil {
				return err
			}
		}
		out = database.TenantContactAddress{ContactID: contactID, Label: n.Label, Address: n.Address, Ubigeo: n.Ubigeo, Country: n.Country}
		if makePrimary {
			out.IsPrimary = true
			one := int8(1)
			out.PrimaryFlag = &one
		}
		if err := tx.Create(&out).Error; err != nil {
			return err
		}
		return database.RefreshContactAddressMirror(tx, contactID)
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateAddress cambia los datos de una dirección. Marcarla principal pasa la principal a esta; para quitarle la principal se
// marca otra (un contacto con direcciones siempre tiene una).
func (s *ContactService) UpdateAddress(contactID, addressID uint, in AddressInput) (*database.TenantContactAddress, error) {
	n, err := normalizeAddressInput(s.db, in)
	if err != nil {
		return nil, err
	}
	var out database.TenantContactAddress
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if err := lockContact(tx, contactID); err != nil {
			return err
		}
		if err := tx.Where("id = ? AND contact_id = ?", addressID, contactID).First(&out).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAddressNotFound
			}
			return err
		}
		if n.IsPrimary && !out.IsPrimary {
			if err := tx.Model(&database.TenantContactAddress{}).Where("contact_id = ?", contactID).
				UpdateColumns(map[string]interface{}{"is_primary": false, "primary_flag": nil}).Error; err != nil {
				return err
			}
			out.IsPrimary = true
			one := int8(1)
			out.PrimaryFlag = &one
		}
		out.Label, out.Address, out.Ubigeo, out.Country = n.Label, n.Address, n.Ubigeo, n.Country
		if err := tx.Save(&out).Error; err != nil {
			return err
		}
		return database.RefreshContactAddressMirror(tx, contactID)
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// SetPrimaryAddress marca una dirección como la principal.
func (s *ContactService) SetPrimaryAddress(contactID, addressID uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := lockContact(tx, contactID); err != nil {
			return err
		}
		var a database.TenantContactAddress
		if err := tx.Where("id = ? AND contact_id = ?", addressID, contactID).First(&a).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAddressNotFound
			}
			return err
		}
		if err := tx.Model(&database.TenantContactAddress{}).Where("contact_id = ?", contactID).
			UpdateColumns(map[string]interface{}{"is_primary": false, "primary_flag": nil}).Error; err != nil {
			return err
		}
		if err := tx.Model(&database.TenantContactAddress{}).Where("id = ?", addressID).
			UpdateColumns(map[string]interface{}{"is_primary": true, "primary_flag": int8(1)}).Error; err != nil {
			return err
		}
		return database.RefreshContactAddressMirror(tx, contactID)
	})
}

// DeleteAddress elimina (lógicamente) una dirección. Si era la principal, la siguiente más antigua pasa a serlo. Los documentos ya
// emitidos no cambian: llevan su propia copia de la dirección.
func (s *ContactService) DeleteAddress(contactID, addressID uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := lockContact(tx, contactID); err != nil {
			return err
		}
		var a database.TenantContactAddress
		if err := tx.Where("id = ? AND contact_id = ?", addressID, contactID).First(&a).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAddressNotFound
			}
			return err
		}
		if err := tx.Model(&database.TenantContactAddress{}).Where("id = ?", addressID).
			UpdateColumns(map[string]interface{}{"is_primary": false, "primary_flag": nil}).Error; err != nil {
			return err
		}
		if err := tx.Delete(&database.TenantContactAddress{}, addressID).Error; err != nil {
			return err
		}
		if err := database.PromoteContactPrimaryAddress(tx, contactID); err != nil {
			return err
		}
		return database.RefreshContactAddressMirror(tx, contactID)
	})
}
