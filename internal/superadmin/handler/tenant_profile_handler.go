package handler

import (
	"errors"
	"strconv"

	"tukifac/internal/superadmin/service"

	"github.com/gofiber/fiber/v3"
)

func profileError(c fiber.Ctx, err error) error {
	status := fiber.StatusInternalServerError
	switch {
	case errors.Is(err, service.ErrProfileTenantNotFound):
		status = fiber.StatusNotFound
	case errors.Is(err, service.ErrProfileInput):
		status = fiber.StatusBadRequest
	}
	return c.Status(status).JSON(fiber.Map{"error": err.Error()})
}

func profileTenantID(c fiber.Ctx) (uint, bool) {
	id, err := strconv.ParseUint(c.Params("id"), 10, 32)
	return uint(id), err == nil && id > 0
}

// GET /api/superadmin/tenants/profile-options
func (h *TenantHandler) ProfileOptionsAPI(c fiber.Ctx) error {
	sellers, channels, err := h.svc.ProfileOptions()
	if err != nil {
		return profileError(c, err)
	}
	return c.JSON(fiber.Map{"sellers": sellers, "channels": channels})
}

// GET /api/superadmin/tenants/:id/profile
func (h *TenantHandler) GetProfileAPI(c fiber.Ctx) error {
	id, ok := profileTenantID(c)
	if !ok {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ID inválido"})
	}
	profile, notes, err := h.svc.GetProfile(id)
	if err != nil {
		return profileError(c, err)
	}
	return c.JSON(fiber.Map{"profile": profile, "notes": notes})
}

// PUT /api/superadmin/tenants/:id/profile
func (h *TenantHandler) SaveProfileAPI(c fiber.Ctx) error {
	id, ok := profileTenantID(c)
	if !ok {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ID inválido"})
	}
	var in service.TenantProfileInput
	if err := c.Bind().JSON(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "JSON inválido"})
	}
	profile, err := h.svc.SaveProfile(id, in)
	if err != nil {
		return profileError(c, err)
	}
	return c.JSON(fiber.Map{"profile": profile})
}

// POST /api/superadmin/tenants/:id/notes
func (h *TenantHandler) AddNoteAPI(c fiber.Ctx) error {
	id, ok := profileTenantID(c)
	if !ok {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ID inválido"})
	}
	var in struct {
		Note        string `json:"note"`
		NextContact string `json:"next_contact"`
		NoticeFor   string `json:"notice_for"`
	}
	if err := c.Bind().JSON(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "JSON inválido"})
	}
	authorID, _ := c.Locals("sa_user_id").(uint)
	email, _ := c.Locals("sa_user_email").(string)
	note, err := h.svc.AddNote(id, authorID, email, in.Note, in.NextContact, in.NoticeFor)
	if err != nil {
		return profileError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"note": note})
}

// GET /api/superadmin/tenants/report?from=AAAA-MM&to=AAAA-MM
func (h *TenantHandler) ReportAPI(c fiber.Ctx) error {
	report, err := h.svc.Report(c.Query("from"), c.Query("to"))
	if err != nil {
		return profileError(c, err)
	}
	return c.JSON(report)
}
