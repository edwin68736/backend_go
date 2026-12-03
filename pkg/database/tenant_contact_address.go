package database

import (
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

// MaxContactAddresses tope de direcciones activas por cliente/proveedor.
const MaxContactAddresses = 20

// TenantContactAddress es una dirección de un cliente o proveedor (tenant_contacts). Un contacto puede tener varias; exactamente
// una es la principal. Las columnas address/ubigeo/country de tenant_contacts se conservan como ESPEJO de la principal (todo el
// código y las apps que ya leen esos campos siguen funcionando); cualquier cambio de direcciones los vuelve a sincronizar con
// RefreshContactAddressMirror. Un documento no apunta a esta tabla para su contenido fiscal: usa su propia copia congelada (F3).
//
// «Una sola principal» la garantiza la BD con el índice único (contact_id, primary_flag): primary_flag vale 1 en la principal y
// NULL en las demás (los NULL no chocan entre sí en MySQL/MariaDB/SQLite). Borrar es lógico (deleted_at) y siempre deja
// primary_flag en NULL para liberar el lugar de la principal.
type TenantContactAddress struct {
	ID          uint           `gorm:"primaryKey" json:"id"`
	ContactID   uint           `gorm:"not null;uniqueIndex:ux_contact_address_primary,priority:1" json:"contact_id"`
	Label       string         `gorm:"size:60;not null;default:''" json:"label"`
	Address     string         `gorm:"size:255;not null;default:''" json:"address"`
	Ubigeo      string         `gorm:"size:6;not null;default:''" json:"ubigeo"`
	Country     string         `gorm:"size:2;not null;default:''" json:"country"` // ISO alfa-2; vacío = Perú
	IsPrimary   bool           `gorm:"not null;default:false" json:"is_primary"`
	PrimaryFlag *int8          `gorm:"column:primary_flag;uniqueIndex:ux_contact_address_primary,priority:2" json:"-"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `gorm:"index" json:"-"`
}

func (TenantContactAddress) TableName() string { return "tenant_contact_addresses" }

// ContactPrimaryLabel etiqueta de la dirección que nace de los datos que el contacto ya tenía.
const ContactPrimaryLabel = "Principal"

func primaryFlagOne() *int8 { one := int8(1); return &one }

// RefreshContactAddressMirror copia la dirección principal activa a tenant_contacts.address/ubigeo/country (o los deja vacíos si
// el contacto ya no tiene direcciones). Es la única vía por la que cambia el espejo cuando se editan las direcciones.
func RefreshContactAddressMirror(tx *gorm.DB, contactID uint) error {
	var primary TenantContactAddress
	err := tx.Where("contact_id = ? AND is_primary = ?", contactID, true).First(&primary).Error
	mirror := map[string]interface{}{"address": "", "ubigeo": "", "country": ""}
	if err == nil {
		mirror = map[string]interface{}{"address": primary.Address, "ubigeo": primary.Ubigeo, "country": primary.Country}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return tx.Unscoped().Model(&TenantContact{}).Where("id = ?", contactID).UpdateColumns(mirror).Error
}

// PromoteContactPrimaryAddress deja como principal a la dirección activa más antigua cuando el contacto se quedó sin principal.
func PromoteContactPrimaryAddress(tx *gorm.DB, contactID uint) error {
	var n int64
	if err := tx.Model(&TenantContactAddress{}).Where("contact_id = ? AND is_primary = ?", contactID, true).Count(&n).Error; err != nil || n > 0 {
		return err
	}
	var next TenantContactAddress
	err := tx.Where("contact_id = ?", contactID).Order("id ASC").First(&next).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return tx.Model(&TenantContactAddress{}).Where("id = ?", next.ID).
		UpdateColumns(map[string]interface{}{"is_primary": true, "primary_flag": primaryFlagOne()}).Error
}

// SetContactPrimaryAddress es la vía de los escritores que solo conocen UNA dirección (apps y pantallas que mandan
// address/ubigeo/country, importación de Excel, guías, alta del cliente genérico): actualiza la dirección principal del contacto
// o la crea, sin tocar las demás. Con dirección y ubigeo vacíos se retira la principal (y la siguiente pasa a serlo). Siempre
// termina con el espejo sincronizado. Para contactos sin la tabla (BD sin migrar) no hace nada.
func SetContactPrimaryAddress(tx *gorm.DB, contactID uint, address, ubigeo, country string) error {
	if contactID == 0 || !tx.Migrator().HasTable(&TenantContactAddress{}) {
		return nil
	}
	address, ubigeo, country = strings.TrimSpace(address), strings.TrimSpace(ubigeo), strings.ToUpper(strings.TrimSpace(country))
	var primary TenantContactAddress
	err := tx.Where("contact_id = ? AND is_primary = ?", contactID, true).First(&primary).Error
	found := err == nil
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	switch {
	case address == "" && ubigeo == "":
		if found {
			if err := tx.Model(&TenantContactAddress{}).Where("id = ?", primary.ID).
				UpdateColumns(map[string]interface{}{"is_primary": false, "primary_flag": nil}).Error; err != nil {
				return err
			}
			if err := tx.Delete(&TenantContactAddress{}, primary.ID).Error; err != nil {
				return err
			}
			if err := PromoteContactPrimaryAddress(tx, contactID); err != nil {
				return err
			}
		}
	case found:
		if err := tx.Model(&TenantContactAddress{}).Where("id = ?", primary.ID).
			UpdateColumns(map[string]interface{}{"address": address, "ubigeo": ubigeo, "country": country, "updated_at": time.Now()}).Error; err != nil {
			return err
		}
	default:
		row := TenantContactAddress{ContactID: contactID, Label: ContactPrimaryLabel, Address: address, Ubigeo: ubigeo, Country: country,
			IsPrimary: true, PrimaryFlag: primaryFlagOne()}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
	}
	return RefreshContactAddressMirror(tx, contactID)
}
