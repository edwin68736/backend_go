package handler

import (
	"errors"
	"strconv"

	"tukifac/internal/contacts/service"

	"github.com/gofiber/fiber/v3"
	"gorm.io/gorm"
)

type addressBody struct {
	ID        uint   `json:"id"`
	Label     string `json:"label"`
	Address   string `json:"address"`
	Ubigeo    string `json:"ubigeo"`
	Country   string `json:"country"`
	IsPrimary bool   `json:"is_primary"`
}

func (b addressBody) toInput() service.AddressInput {
	return service.AddressInput{ID: b.ID, Label: b.Label, Address: b.Address, Ubigeo: b.Ubigeo, Country: b.Country, IsPrimary: b.IsPrimary}
}

func addressesToInputs(list []addressBody) []service.AddressInput {
	if list == nil {
		return nil // el cliente no mandó la lista (apps antiguas): ver ContactInput.Addresses
	}
	out := make([]service.AddressInput, 0, len(list))
	for _, a := range list {
		out = append(out, a.toInput())
	}
	return out
}

func addressError(c fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, service.ErrAddressNotFound), errors.Is(err, gorm.ErrRecordNotFound):
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "No encontrado"})
	default:
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
}

// addressParams lee :id y :addressId y valida el alcance del rol sobre el contacto.
func addressParams(c fiber.Ctx, svc *service.ContactService, needAll, withAddress bool) (contactID, addressID uint, err error) {
	id, perr := strconv.ParseUint(c.Params("id"), 10, 32)
	if perr != nil {
		return 0, 0, c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ID inválido"})
	}
	if withAddress {
		aid, aerr := strconv.ParseUint(c.Params("addressId"), 10, 32)
		if aerr != nil {
			return 0, 0, c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ID de dirección inválido"})
		}
		addressID = uint(aid)
	}
	if status := scopedContactStatus(c, svc, uint(id), needAll); status != 0 {
		return 0, 0, contactAccessError(c, status)
	}
	return uint(id), addressID, nil
}

// ListAddressesAPI GET /api/contacts/:id/addresses
func (h *ContactHandler) ListAddressesAPI(c fiber.Ctx) error {
	svc := service.NewContactService(db(c))
	id, _, err := addressParams(c, svc, false, false)
	if err != nil || id == 0 {
		return err
	}
	rows, lerr := svc.ListAddresses(id)
	if lerr != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": lerr.Error()})
	}
	return c.JSON(fiber.Map{"data": rows})
}

// AddAddressAPI POST /api/contacts/:id/addresses
func (h *ContactHandler) AddAddressAPI(c fiber.Ctx) error {
	var body addressBody
	if berr := c.Bind().JSON(&body); berr != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Datos inválidos"})
	}
	svc := service.NewContactService(db(c))
	id, _, err := addressParams(c, svc, true, false)
	if err != nil || id == 0 {
		return err
	}
	row, aerr := svc.AddAddress(id, body.toInput())
	if aerr != nil {
		return addressError(c, aerr)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"data": row})
}

// UpdateAddressAPI PUT /api/contacts/:id/addresses/:addressId
func (h *ContactHandler) UpdateAddressAPI(c fiber.Ctx) error {
	var body addressBody
	if berr := c.Bind().JSON(&body); berr != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Datos inválidos"})
	}
	svc := service.NewContactService(db(c))
	id, aid, err := addressParams(c, svc, true, true)
	if err != nil || id == 0 {
		return err
	}
	row, uerr := svc.UpdateAddress(id, aid, body.toInput())
	if uerr != nil {
		return addressError(c, uerr)
	}
	return c.JSON(fiber.Map{"data": row})
}

// SetPrimaryAddressAPI PATCH /api/contacts/:id/addresses/:addressId/primary
func (h *ContactHandler) SetPrimaryAddressAPI(c fiber.Ctx) error {
	svc := service.NewContactService(db(c))
	id, aid, err := addressParams(c, svc, true, true)
	if err != nil || id == 0 {
		return err
	}
	if perr := svc.SetPrimaryAddress(id, aid); perr != nil {
		return addressError(c, perr)
	}
	return c.JSON(fiber.Map{"success": true})
}

// DeleteAddressAPI DELETE /api/contacts/:id/addresses/:addressId
func (h *ContactHandler) DeleteAddressAPI(c fiber.Ctx) error {
	svc := service.NewContactService(db(c))
	id, aid, err := addressParams(c, svc, true, true)
	if err != nil || id == 0 {
		return err
	}
	if derr := svc.DeleteAddress(id, aid); derr != nil {
		return addressError(c, derr)
	}
	return c.JSON(fiber.Map{"success": true})
}
