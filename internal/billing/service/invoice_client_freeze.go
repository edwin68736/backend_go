package service

import (
	"encoding/json"
	"strings"

	"tukifac/pkg/database"
	"tukifac/pkg/facturador"
)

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
