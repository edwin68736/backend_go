package handler

import (
	"errors"
	"strconv"
	"strings"

	"tukifac/internal/restaurant/service"
	"tukifac/internal/stockavailability"
	"tukifac/pkg/database"

	"github.com/gofiber/fiber/v3"
)

const maxAvailabilityLines = 200

// withShortages añade a una respuesta de error el detalle de los faltantes de stock.
func withShortages(payload fiber.Map, err error) fiber.Map {
	var stockErr *stockavailability.InsufficientError
	if errors.As(err, &stockErr) {
		payload["code"] = "INSUFFICIENT_STOCK"
		payload["shortages"] = stockErr.Shortages
	}
	return payload
}

func queryIDs(raw string) []uint {
	var ids []uint
	for _, part := range strings.Split(raw, ",") {
		if n, err := strconv.ParseUint(strings.TrimSpace(part), 10, 32); err == nil && n > 0 && len(ids) < maxAvailabilityLines {
			ids = append(ids, uint(n))
		}
	}
	return ids
}

// GET /api/restaurant/availability?product_ids=1,2
func (h *RestaurantHandler) GetAvailability(c fiber.Ctx) error {
	out, err := svc(c).MenuAvailability(recipeBranch(c), queryIDs(c.Query("product_ids")))
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"data": out})
}

// POST /api/restaurant/availability/check  { session_id?, for?: "order"|"bill", items: [...] }
func (h *RestaurantHandler) CheckAvailability(c fiber.Ctx) error {
	var body struct {
		SessionID uint                   `json:"session_id"`
		For       string                 `json:"for"`
		Items     []service.NewOrderItem `json:"items"`
	}
	if err := c.Bind().JSON(&body); err != nil || len(body.Items) > maxAvailabilityLines {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "datos inválidos"})
	}
	branchID := recipeBranch(c)
	if body.SessionID > 0 {
		if ok, gerr := guardSession(c, body.SessionID, false); !ok {
			return gerr
		}
		var sess database.TenantTableSession
		if err := db(c).Select("id", "branch_id").First(&sess, body.SessionID).Error; err != nil {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "sesión no encontrada"})
		}
		branchID = sess.BranchID
	}
	shortages, err := svc(c).CheckCart(branchID, body.SessionID, body.Items, body.For == "bill")
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"data": fiber.Map{"ok": len(shortages) == 0, "shortages": shortages}})
}
