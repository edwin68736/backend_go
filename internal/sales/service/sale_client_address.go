package service

import (
	"tukifac/pkg/database"

	"gorm.io/gorm"
)

// saveSaleClientAddress congela la dirección del cliente en la venta recién creada, dentro de su misma transacción: o queda la
// venta con su dirección o no queda nada. Una conversión de nota de venta hereda la de la nota cuando el cliente es el mismo y no
// se eligió otra; en cualquier otro caso se resuelve la elegida o la principal vigente.
func saveSaleClientAddress(tx *gorm.DB, sale *database.TenantSale, input *CreateSaleInput) error {
	if sale.ContactID == nil || *sale.ContactID == 0 {
		return nil
	}
	if input.CopyClientAddressFromSaleID > 0 && (input.ContactAddressID == nil || *input.ContactAddressID == 0) {
		copied, err := database.CopySaleClientAddress(tx, input.CopyClientAddressFromSaleID, sale.ID)
		if err != nil || copied {
			return err
		}
	}
	return database.SaveSaleClientAddress(tx, sale.ID, *sale.ContactID, input.ContactAddressID)
}
