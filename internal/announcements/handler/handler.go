// Package handler: API de avisos globales (superadmin) y lectura para los tenants.
package handler

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"tukifac/internal/announcements/service"
	"tukifac/pkg/database"

	"github.com/gofiber/fiber/v3"
)

type Handler struct{}

func New() *Handler { return &Handler{} }

func svc() *service.Service { return service.New(database.CentralDB) }

func fail(c fiber.Ctx, err error) error {
	if err == service.ErrNotFound {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	if v, ok := service.IsValidation(err); ok {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": v.Msg})
	}
	return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Error interno: " + err.Error()})
}

func idParam(c fiber.Ctx) (uint, bool) {
	n, err := strconv.ParseUint(c.Params("id"), 10, 32)
	if err != nil || n == 0 {
		_ = c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ID inválido"})
		return 0, false
	}
	return uint(n), true
}

func actor(c fiber.Ctx) uint {
	uid, _ := c.Locals("sa_user_id").(uint)
	return uid
}

func audit(c fiber.Ctx, action string, id uint, payload any) {
	b, _ := json.Marshal(payload)
	database.WriteAuditLog(&database.AuditLog{
		UserID: actor(c), Action: action, Entity: "announcement", EntityID: id, Payload: string(b), IPAddress: c.IP(),
	})
}

type body struct {
	Title    string  `json:"title"`
	Body     string  `json:"body"`
	Product  string  `json:"product"`
	StartsAt *string `json:"starts_at"`
	EndsAt   *string `json:"ends_at"`
}

func parseTime(s *string) (*time.Time, bool) {
	if s == nil || strings.TrimSpace(*s) == "" {
		return nil, true
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(*s))
	if err != nil {
		return nil, false
	}
	return &t, true
}

func (b body) input(c fiber.Ctx) (service.Input, bool) {
	from, ok1 := parseTime(b.StartsAt)
	to, ok2 := parseTime(b.EndsAt)
	if !ok1 || !ok2 {
		_ = c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Fecha de vigencia inválida"})
		return service.Input{}, false
	}
	return service.Input{Title: b.Title, Body: b.Body, Product: b.Product, StartsAt: from, EndsAt: to, By: actor(c)}, true
}

func (h *Handler) List(c fiber.Ctx) error {
	rows, err := svc().List()
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(fiber.Map{"data": rows})
}

func (h *Handler) Create(c fiber.Ctx) error {
	var b body
	if err := c.Bind().Body(&b); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Datos inválidos"})
	}
	in, ok := b.input(c)
	if !ok {
		return nil
	}
	row, err := svc().Create(in)
	if err != nil {
		return fail(c, err)
	}
	audit(c, "announcement.create", row.ID, fiber.Map{"title": row.Title, "product": row.Product})
	return c.Status(fiber.StatusCreated).JSON(row)
}

func (h *Handler) Update(c fiber.Ctx) error {
	id, ok := idParam(c)
	if !ok {
		return nil
	}
	var b body
	if err := c.Bind().Body(&b); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Datos inválidos"})
	}
	in, ok := b.input(c)
	if !ok {
		return nil
	}
	row, err := svc().Update(id, in)
	if err != nil {
		return fail(c, err)
	}
	audit(c, "announcement.update", id, fiber.Map{"title": row.Title, "revision": row.Revision})
	return c.JSON(row)
}

func (h *Handler) setActive(c fiber.Ctx, active bool) error {
	id, ok := idParam(c)
	if !ok {
		return nil
	}
	row, err := svc().SetActive(id, active, actor(c))
	if err != nil {
		return fail(c, err)
	}
	action := "announcement.deactivate"
	if active {
		action = "announcement.activate"
	}
	audit(c, action, id, fiber.Map{"title": row.Title})
	return c.JSON(row)
}

func (h *Handler) Activate(c fiber.Ctx) error   { return h.setActive(c, true) }
func (h *Handler) Deactivate(c fiber.Ctx) error { return h.setActive(c, false) }

func (h *Handler) Delete(c fiber.Ctx) error {
	id, ok := idParam(c)
	if !ok {
		return nil
	}
	if err := svc().Delete(id); err != nil {
		return fail(c, err)
	}
	audit(c, "announcement.delete", id, nil)
	return c.JSON(fiber.Map{"success": true})
}

// Preview POST /announcements/preview: devuelve el HTML ya sanitizado tal como se guardaría (vista previa fiel).
func (h *Handler) Preview(c fiber.Ctx) error {
	var b body
	if err := c.Bind().Body(&b); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Datos inválidos"})
	}
	if len(b.Body) > service.MaxBodyLen {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "El mensaje es demasiado largo"})
	}
	return c.JSON(fiber.Map{"body_html": service.SanitizeHTML(b.Body)})
}

// ActiveForTenant GET /api/announcements/active?product=tukifac|tukichef — {announcement: {...}|null}.
func (h *Handler) ActiveForTenant(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	if database.CentralDB == nil {
		return c.JSON(fiber.Map{"announcement": nil})
	}
	return c.JSON(fiber.Map{"announcement": svc().Active(c.Query("product"), time.Now())})
}
