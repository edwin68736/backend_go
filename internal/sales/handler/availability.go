package handler

import (
	"strconv"
	"strings"

	"tukifac/internal/sales/service"
	"tukifac/pkg/branch"

	"github.com/gofiber/fiber/v3"
)

const maxAvailabilityLines = 200

func availabilityBranch(c fiber.Ctx, requested uint) uint {
	if requested > 0 {
		if b := branch.ResolveReadBranchFilter(c, requested); b > 0 && b != branch.NoBranchFilter {
			return b
		}
	}
	return branch.ActiveBranchID(c)
}

// GET /api/sales/availability?branch_id=1&product_ids=1,2
func (h *SaleHandler) AvailabilityAPI(c fiber.Ctx) error {
	var ids []uint
	for _, part := range strings.Split(c.Query("product_ids"), ",") {
		if n, err := strconv.ParseUint(strings.TrimSpace(part), 10, 32); err == nil && n > 0 && len(ids) < maxAvailabilityLines {
			ids = append(ids, uint(n))
		}
	}
	requested, _ := strconv.ParseUint(c.Query("branch_id"), 10, 32)
	out, err := service.NewSaleService(db(c)).Availability(availabilityBranch(c, uint(requested)), ids)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"data": out})
}

// POST /api/sales/availability/check  { branch_id?, items: [{product_id, presentation_id, sale_unit_id, quantity, combo_json}] }
func (h *SaleHandler) CheckAvailabilityAPI(c fiber.Ctx) error {
	var body struct {
		BranchID uint               `json:"branch_id"`
		Items    []service.CartLine `json:"items"`
	}
	if err := c.Bind().JSON(&body); err != nil || len(body.Items) > maxAvailabilityLines {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "datos inválidos"})
	}
	shortages, err := service.NewSaleService(db(c)).CheckCart(availabilityBranch(c, body.BranchID), body.Items)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"data": fiber.Map{"ok": len(shortages) == 0, "shortages": shortages}})
}
