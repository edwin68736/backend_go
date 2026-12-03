package database

import (
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

// ErrSaleAddressInvalid la dirección pedida no existe o no es del cliente de la venta.
var ErrSaleAddressInvalid = errors.New("la dirección elegida no pertenece al cliente")

// TenantSaleClientAddress es la dirección del cliente TAL COMO QUEDÓ al registrar la venta (una fila por venta). Es la copia
// congelada: editar o borrar después la dirección del cliente no la cambia, y es de donde el comprobante electrónico y el PDF
// toman la dirección. ContactAddressID solo es referencia (de cuál de las direcciones del cliente salió); el contenido fiscal
// es el de esta fila.
//
// Una fila SIEMPRE se guarda cuando la venta tiene cliente, aun con dirección vacía: así «sin dirección» también queda congelado
// y un reintento no recoge una dirección que el cliente recibió después. Las ventas anteriores a V203 no tienen fila y siguen
// leyendo el contacto como siempre.
type TenantSaleClientAddress struct {
	ID               uint      `gorm:"primaryKey" json:"id"`
	SaleID           uint      `gorm:"not null;uniqueIndex:ux_sale_client_address_sale" json:"sale_id"`
	ContactID        uint      `gorm:"not null;default:0" json:"contact_id"` // cliente al que pertenecía la dirección al venderla
	ContactAddressID *uint     `gorm:"index" json:"contact_address_id,omitempty"`
	Label            string    `gorm:"size:60;not null;default:''" json:"label"`
	Address          string    `gorm:"size:255;not null;default:''" json:"address"`
	Ubigeo           string    `gorm:"size:6;not null;default:''" json:"ubigeo"`
	Country          string    `gorm:"size:2;not null;default:''" json:"country"`
	CreatedAt        time.Time `json:"created_at"`
}

func (TenantSaleClientAddress) TableName() string { return "tenant_sale_client_addresses" }

// ResolveContactAddressForSale decide qué dirección lleva la venta: la pedida (debe ser activa y del contacto) o, sin pedido, la
// principal; si el contacto aún no tiene filas, lo que dicen sus columnas address/ubigeo/country (BD sin backfill).
func ResolveContactAddressForSale(db *gorm.DB, contactID uint, addressID *uint) (*TenantSaleClientAddress, error) {
	if contactID == 0 {
		return nil, nil
	}
	hasTable := db.Migrator().HasTable(&TenantContactAddress{})
	if addressID != nil && *addressID > 0 {
		if !hasTable {
			return nil, ErrSaleAddressInvalid
		}
		var a TenantContactAddress
		if err := db.Where("id = ? AND contact_id = ?", *addressID, contactID).First(&a).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrSaleAddressInvalid
			}
			return nil, err
		}
		id := a.ID
		return &TenantSaleClientAddress{ContactAddressID: &id, Label: a.Label, Address: strings.TrimSpace(a.Address),
			Ubigeo: strings.TrimSpace(a.Ubigeo), Country: a.Country}, nil
	}
	if hasTable {
		var a TenantContactAddress
		err := db.Where("contact_id = ? AND is_primary = ?", contactID, true).First(&a).Error
		if err == nil {
			id := a.ID
			return &TenantSaleClientAddress{ContactAddressID: &id, Label: a.Label, Address: strings.TrimSpace(a.Address),
				Ubigeo: strings.TrimSpace(a.Ubigeo), Country: a.Country}, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}
	var c TenantContact
	if err := db.Unscoped().Select("address", "ubigeo", "country").First(&c, contactID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return &TenantSaleClientAddress{}, nil
		}
		return nil, err
	}
	addr, ubi := NormalizeTenantContactAddressUbigeo(c.Address, c.Ubigeo)
	return &TenantSaleClientAddress{Address: addr, Ubigeo: ubi, Country: c.Country}, nil
}

// SaveSaleClientAddress congela la dirección de la venta (ver TenantSaleClientAddress). No hace nada si la tabla aún no existe
// (BD sin migrar) o si la venta no tiene cliente.
func SaveSaleClientAddress(tx *gorm.DB, saleID, contactID uint, addressID *uint) error {
	if saleID == 0 || contactID == 0 || !tx.Migrator().HasTable(&TenantSaleClientAddress{}) {
		return nil
	}
	row, err := ResolveContactAddressForSale(tx, contactID, addressID)
	if err != nil || row == nil {
		return err
	}
	row.SaleID, row.ContactID = saleID, contactID
	return tx.Create(row).Error
}

// SaveSaleClientAddressText congela en la venta una dirección ESCRITA por el usuario (la guía de remisión lleva la que se tipeó o se
// eligió en el formulario, que es la que se envió a SUNAT), sin tocar el directorio del cliente. Si coincide con una de las
// direcciones del contacto se guarda su id como referencia. Sin tabla o sin cliente no hace nada.
func SaveSaleClientAddressText(tx *gorm.DB, saleID, contactID uint, address, ubigeo string) error {
	if saleID == 0 || contactID == 0 || !tx.Migrator().HasTable(&TenantSaleClientAddress{}) {
		return nil
	}
	address, ubigeo = NormalizeTenantContactAddressUbigeo(address, ubigeo)
	row := TenantSaleClientAddress{SaleID: saleID, ContactID: contactID, Address: address, Ubigeo: ubigeo}
	if tx.Migrator().HasTable(&TenantContactAddress{}) {
		var a TenantContactAddress
		if err := tx.Where("contact_id = ? AND address = ? AND ubigeo = ?", contactID, address, ubigeo).First(&a).Error; err == nil {
			id := a.ID
			row.ContactAddressID, row.Label, row.Country = &id, a.Label, a.Country
		}
	}
	return tx.Create(&row).Error
}

// CopySaleClientAddress copia la dirección congelada de una venta a otra (nota de venta → comprobante electrónico: el cliente
// recibe en la factura la misma dirección que se eligió al vender la nota). Devuelve false si la venta origen no tenía fila.
func CopySaleClientAddress(tx *gorm.DB, fromSaleID, toSaleID uint) (bool, error) {
	if fromSaleID == 0 || toSaleID == 0 || !tx.Migrator().HasTable(&TenantSaleClientAddress{}) {
		return false, nil
	}
	var src TenantSaleClientAddress
	if err := tx.Where("sale_id = ?", fromSaleID).First(&src).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	src.ID, src.SaleID, src.CreatedAt = 0, toSaleID, time.Time{}
	return true, tx.Create(&src).Error
}

// LoadSaleClientAddress devuelve la dirección congelada de la venta, o nil si no tiene (venta anterior a V203, tabla ausente).
//
// contactID es el cliente ACTUAL de la venta: si la fila es de otro cliente (la venta cambió de cliente) no se usa.
func LoadSaleClientAddress(db *gorm.DB, saleID, contactID uint) *TenantSaleClientAddress {
	if saleID == 0 || !db.Migrator().HasTable(&TenantSaleClientAddress{}) {
		return nil
	}
	var row TenantSaleClientAddress
	if err := db.Where("sale_id = ?", saleID).First(&row).Error; err != nil {
		return nil
	}
	if row.ContactID != 0 && contactID != 0 && row.ContactID != contactID {
		return nil
	}
	return &row
}
