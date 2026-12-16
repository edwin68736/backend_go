package handler

import (
	"strconv"

	"tukifac/internal/ecommerce/service"

	"github.com/gofiber/fiber/v3"
)

// ListAdminProductsAPI productos publicados en la tienda con su descuento (vista «Productos»).
func (h *EcommerceHandler) ListAdminProductsAPI(c fiber.Ctx) error {
	catID, _ := strconv.ParseUint(c.Query("category_id"), 10, 32)
	page, _ := strconv.Atoi(c.Query("page"))
	perPage, _ := strconv.Atoi(c.Query("per_page"))
	items, total, err := service.NewEcommerceService(db(c)).ListAdminProducts(c.Query("q"), uint(catID), page, perPage)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"data": items, "total": total})
}

// SetProductDiscountsAPI aplica un descuento (porcentaje o monto fijo) a varios productos.
func (h *EcommerceHandler) SetProductDiscountsAPI(c fiber.Ctx) error {
	var body struct {
		IDs   []uint  `json:"ids"`
		Mode  string  `json:"mode"`
		Value float64 `json:"value"`
	}
	if err := c.Bind().JSON(&body); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "datos inválidos"})
	}
	res, err := service.NewEcommerceService(db(c)).SetDiscounts(body.IDs, body.Mode, body.Value)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"data": res})
}

// ClearProductDiscountsAPI quita el descuento de varios productos.
func (h *EcommerceHandler) ClearProductDiscountsAPI(c fiber.Ctx) error {
	var body struct {
		IDs []uint `json:"ids"`
	}
	if err := c.Bind().JSON(&body); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "datos inválidos"})
	}
	n, err := service.NewEcommerceService(db(c)).ClearDiscounts(body.IDs)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"cleared": n})
}
