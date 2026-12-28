package handler

import (
	"time"

	"tukifac/internal/equipos/service"

	"github.com/gofiber/fiber/v3"
)

const xlsxMime = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

// ShalomExportPreview revisa los pedidos seleccionados antes de exportarlos al formato de Shalom.
func (h *Handler) ShalomExportPreview(c fiber.Ctx) error {
	var in struct {
		OrderIDs []uint `json:"order_ids"`
	}
	if err := c.Bind().JSON(&in); err != nil {
		return badBody(c)
	}
	res, err := svc().ShalomExportPreview(in.OrderIDs)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(fiber.Map{"data": res})
}

// ShalomExport devuelve el Excel de carga masiva de Shalom.
func (h *Handler) ShalomExport(c fiber.Ctx) error {
	var in struct {
		Rows []service.ShalomExportRow `json:"rows"`
	}
	if err := c.Bind().JSON(&in); err != nil {
		return badBody(c)
	}
	file, err := svc().ShalomExport(in.Rows)
	if err != nil {
		return fail(c, err)
	}
	audit(c, "equip_shalom_export", "equip_order", 0, in)
	name := "Shalom-masivo-" + time.Now().UTC().Add(-5*time.Hour).Format("2006-01-02") + ".xlsx"
	c.Set(fiber.HeaderContentType, xlsxMime)
	c.Set(fiber.HeaderContentDisposition, `attachment; filename="`+name+`"`)
	return c.Send(file)
}
