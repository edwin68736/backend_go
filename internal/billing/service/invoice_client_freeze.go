package service

import (
	"encoding/json"
	"strings"

	"tukifac/pkg/database"
	"tukifac/pkg/facturador"

	"gorm.io/gorm"
)

// saleSnapshotAddress devuelve la dirección del cliente congelada en la venta al registrarla (tenant_sale_client_addresses), que
// es la que lleva el comprobante en su primer armado. ok=false si la venta no tiene fila (anterior a V203): se lee el contacto.
//
// Si el comprobante fue rechazado o es una reemisión (se corrige a propósito con datos actuales) y la dirección elegida sigue
// existiendo, se toman sus valores vigentes; si se borró, vale la copia congelada.
func (s *BillingService) saleSnapshotAddress(saleID, contactID uint) (dir, ubigeo string, ok bool) {
	row := database.LoadSaleClientAddress(s.db, saleID, contactID)
	if row == nil {
		return "", "", false
	}
	dir, ubigeo = row.Address, row.Ubigeo
	correcting := s.reissueMode
	if !correcting {
		var inv database.TenantInvoice
		if s.db.Where("sale_id = ?", saleID).First(&inv).Error == nil {
			correcting = strings.EqualFold(strings.TrimSpace(inv.SunatStatus), "rejected")
		}
	}
	if correcting && row.ContactAddressID != nil {
		var live database.TenantContactAddress
		if s.db.First(&live, *row.ContactAddressID).Error == nil {
			dir, ubigeo = live.Address, live.Ubigeo
		}
	}
	dir, ubigeo = database.NormalizeTenantContactAddressUbigeo(dir, ubigeo)
	return dir, ubigeo, true
}

// frozenClientAddress devuelve la dirección del cliente TAL COMO SE ENVIÓ en el intento anterior de este comprobante, para que un
// reintento (reenvío manual, barrido de pendientes, cola, reconciliación) no la cambie si el cliente se editó o se borró entre
// medias. ok=true significa «hay un envío previo de este mismo cliente»: la dirección devuelta (nil incluido: se había enviado
// sin dirección) es la que debe usarse y NO se relee el contacto.
//
// No congela cuando:
//   - reissueMode: es una corrección a propósito de un comprobante rechazado; debe tomar los datos actuales.
//   - el comprobante fue rechazado por SUNAT (misma regla que shouldRegenerateNotePayload).
//   - el cliente de la venta cambió (tipo o número de documento distinto al del payload guardado): es otro adquirente.
//   - no hay payload guardado: es el primer armado, que sí lee el contacto vivo. (El payload solo se guarda cuando el facturador
//     recibió el documento; un primer envío que falla antes de llegar al facturador se reconstruye con el contacto vivo.)
//
// note=true lee note_payload_json (NC/ND); false lee payload_json (factura/boleta).
func (s *BillingService) frozenClientAddress(saleID uint, note bool, tipoDoc, numDoc string) (*facturador.InvoiceAddress, bool) {
	if saleID == 0 || s.reissueMode {
		return nil, false
	}
	var inv database.TenantInvoice
	if err := s.db.Where("sale_id = ?", saleID).First(&inv).Error; err != nil {
		return nil, false
	}
	if strings.EqualFold(strings.TrimSpace(inv.SunatStatus), "rejected") {
		return nil, false
	}
	raw := inv.PayloadJSON
	if note {
		raw = inv.NotePayloadJSON
	}
	if strings.TrimSpace(raw) == "" {
		return nil, false
	}
	var stored struct {
		Client *facturador.InvoiceClient `json:"client"`
	}
	if json.Unmarshal([]byte(raw), &stored) != nil || stored.Client == nil {
		return nil, false
	}
	if stored.Client.TipoDoc != tipoDoc || stored.Client.NumDoc != numDoc {
		return nil, false
	}
	return stored.Client.Address, true
}

// inheritNoteClientAddress congela en la nota (NC/ND) la dirección del cliente: la misma que tenía la venta original al venderla
// (si esa venta tiene dirección congelada) o, si no, la principal vigente del cliente. Sin cliente no hace nada.
func inheritNoteClientAddress(db *gorm.DB, noteID, origSaleID uint, contactID *uint, addressID ...*uint) error {
	if contactID == nil || *contactID == 0 {
		return nil
	}
	if origSaleID > 0 {
		copied, err := database.CopySaleClientAddress(db, origSaleID, noteID)
		if err != nil || copied {
			return err
		}
	}
	var chosen *uint
	if len(addressID) > 0 {
		chosen = addressID[0]
	}
	return database.SaveSaleClientAddress(db, noteID, *contactID, chosen)
}
