package database

import (
	"errors"
	"time"

	"gorm.io/gorm"
)

// Tipos de documento con dirección de proveedor congelada (tenant_document_addresses.doc_kind).
const (
	DocAddressPurchase      = "purchase"
	DocAddressPurchaseOrder = "purchase_order"
)

// TenantDocumentAddress es la dirección del PROVEEDOR tal como quedó en una compra u orden de compra (una fila por documento):
// lo que el PDF muestra no cambia si después se edita o borra la dirección del proveedor. Las ventas usan su propia tabla
// (TenantSaleClientAddress). ContactAddressID solo referencia de cuál salió; el contenido es el de esta fila. Los documentos
// anteriores a V204 no tienen fila y siguen leyendo el contacto.
type TenantDocumentAddress struct {
	ID               uint      `gorm:"primaryKey" json:"id"`
	DocKind          string    `gorm:"size:20;not null;uniqueIndex:ux_document_address_doc,priority:1" json:"doc_kind"`
	DocID            uint      `gorm:"not null;uniqueIndex:ux_document_address_doc,priority:2" json:"doc_id"`
	ContactID        uint      `gorm:"not null;default:0" json:"contact_id"`
	ContactAddressID *uint     `json:"contact_address_id,omitempty"`
	Label            string    `gorm:"size:60;not null;default:''" json:"label"`
	Address          string    `gorm:"size:255;not null;default:''" json:"address"`
	Ubigeo           string    `gorm:"size:6;not null;default:''" json:"ubigeo"`
	Country          string    `gorm:"size:2;not null;default:''" json:"country"`
	CreatedAt        time.Time `json:"created_at"`
}

func (TenantDocumentAddress) TableName() string { return "tenant_document_addresses" }

// SaveDocumentAddress congela (o reemplaza) la dirección del proveedor del documento. Sin proveedor o sin la tabla no hace nada.
func SaveDocumentAddress(tx *gorm.DB, kind string, docID, contactID uint, addressID *uint) error {
	if docID == 0 || contactID == 0 || !tx.Migrator().HasTable(&TenantDocumentAddress{}) {
		return nil
	}
	r, err := ResolveContactAddressForSale(tx, contactID, addressID)
	if err != nil || r == nil {
		return err
	}
	row := TenantDocumentAddress{DocKind: kind, DocID: docID, ContactID: contactID, ContactAddressID: r.ContactAddressID,
		Label: r.Label, Address: r.Address, Ubigeo: r.Ubigeo, Country: r.Country}
	if err := tx.Where("doc_kind = ? AND doc_id = ?", kind, docID).Delete(&TenantDocumentAddress{}).Error; err != nil {
		return err
	}
	return tx.Create(&row).Error
}

// LoadDocumentAddress devuelve la dirección congelada del documento, o nil si no tiene o es de otro proveedor (contactID = el
// proveedor ACTUAL del documento; 0 = no comprobar).
func LoadDocumentAddress(db *gorm.DB, kind string, docID, contactID uint) *TenantDocumentAddress {
	if docID == 0 || !db.Migrator().HasTable(&TenantDocumentAddress{}) {
		return nil
	}
	var row TenantDocumentAddress
	if err := db.Where("doc_kind = ? AND doc_id = ?", kind, docID).First(&row).Error; err != nil {
		return nil
	}
	if row.ContactID != 0 && contactID != 0 && row.ContactID != contactID {
		return nil
	}
	return &row
}

// EnsureDocumentAddress devuelve la dirección del documento; si todavía no tiene (documento anterior a V204) la congela ahora con
// la principal vigente del proveedor y la devuelve.
func EnsureDocumentAddress(db *gorm.DB, kind string, docID, contactID uint) (*TenantDocumentAddress, error) {
	if row := LoadDocumentAddress(db, kind, docID, contactID); row != nil {
		return row, nil
	}
	if err := SaveDocumentAddress(db, kind, docID, contactID, nil); err != nil {
		return nil, err
	}
	row := LoadDocumentAddress(db, kind, docID, contactID)
	if row == nil {
		return nil, errors.New("sin dirección")
	}
	return row, nil
}
