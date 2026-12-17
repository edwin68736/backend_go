package handler

import (
	"errors"

	"tukifac/internal/restaurant/staff"
	"tukifac/pkg/restaurantperm"

	"github.com/gofiber/fiber/v3"
)

type roleBody struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	BaseType    string   `json:"base_type"`
	Permissions []string `json:"permissions"`
}

func roleErrStatus(err error) int {
	switch {
	case errors.Is(err, staff.ErrRoleNotFound):
		return 404
	case errors.Is(err, staff.ErrRoleInUse):
		return 409
	default:
		return 400
	}
}

// GET /api/restaurant/roles
func (h *RestaurantHandler) ListRoles(c fiber.Ctx) error {
	items, err := staff.New(db(c)).ListRoles()
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"data": items})
}

// GET /api/restaurant/permissions/catalog
func (h *RestaurantHandler) PermissionCatalog(c fiber.Ctx) error {
	return c.JSON(fiber.Map{"data": restaurantperm.Catalog, "base_types": restaurantperm.CustomBaseTypes})
}

// POST /api/restaurant/roles
func (h *RestaurantHandler) CreateRole(c fiber.Ctx) error {
	var b roleBody
	if err := c.Bind().JSON(&b); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "JSON inválido"})
	}
	item, err := staff.New(db(c)).CreateRole(b.Name, b.Description, b.BaseType, b.Permissions)
	if err != nil {
		return c.Status(roleErrStatus(err)).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(201).JSON(fiber.Map{"success": true, "data": item})
}

// PUT /api/restaurant/roles/:id
func (h *RestaurantHandler) UpdateRole(c fiber.Ctx) error {
	id, err := parseID(c)
	if err != nil {
		return err
	}
	var b roleBody
	if err := c.Bind().JSON(&b); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "JSON inválido"})
	}
	item, err := staff.New(db(c)).UpdateRole(id, b.Name, b.Description, b.BaseType, b.Permissions)
	if err != nil {
		return c.Status(roleErrStatus(err)).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"success": true, "data": item})
}

// POST /api/restaurant/roles/:id/restore — roles de sistema a sus permisos originales
func (h *RestaurantHandler) RestoreRole(c fiber.Ctx) error {
	id, err := parseID(c)
	if err != nil {
		return err
	}
	item, err := staff.New(db(c)).RestoreSystemRole(id)
	if err != nil {
		return c.Status(roleErrStatus(err)).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"success": true, "data": item})
}

// DELETE /api/restaurant/roles/:id
func (h *RestaurantHandler) DeleteRole(c fiber.Ctx) error {
	id, err := parseID(c)
	if err != nil {
		return err
	}
	if err := staff.New(db(c)).DeleteRole(id); err != nil {
		return c.Status(roleErrStatus(err)).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"success": true})
}
