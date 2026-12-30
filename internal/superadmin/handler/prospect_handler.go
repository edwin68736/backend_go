package handler

import (
	"errors"
	"strconv"
	"strings"

	subsservice "tukifac/internal/subscriptions/service"
	"tukifac/internal/superadmin/service"
	"tukifac/pkg/database"
	"tukifac/pkg/pagination"
	"tukifac/pkg/saas"

	"github.com/gofiber/fiber/v3"
)

type ProspectHandler struct {
	svc *service.ProspectService
}

func NewProspectHandler() *ProspectHandler {
	return &ProspectHandler{svc: service.NewProspectService()}
}

func prospectError(c fiber.Ctx, err error) error {
	status := fiber.StatusInternalServerError
	switch {
	case errors.Is(err, service.ErrProspectNotFound):
		status = fiber.StatusNotFound
	case errors.Is(err, service.ErrProspectState):
		status = fiber.StatusConflict
	case errors.Is(err, service.ErrProfileInput):
		status = fiber.StatusBadRequest
	}
	return c.Status(status).JSON(fiber.Map{"error": err.Error()})
}

func prospectActor(c fiber.Ctx) service.ProspectActor {
	id, _ := c.Locals("sa_user_id").(uint)
	email, _ := c.Locals("sa_user_email").(string)
	role, _ := c.Locals("sa_user_role").(string)
	return service.ProspectActor{ID: id, Email: email, Admin: strings.EqualFold(strings.TrimSpace(role), "superadmin")}
}

func prospectID(c fiber.Ctx) (uint, bool) {
	id, err := strconv.ParseUint(c.Params("id"), 10, 32)
	return uint(id), err == nil && id > 0
}

func badRequest(c fiber.Ctx, msg string) error {
	return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
}

// GET /api/superadmin/prospects?status=&q=&seller=&page=&per_page=
func (h *ProspectHandler) ListAPI(c fiber.Ctx) error {
	page, _ := strconv.Atoi(c.Query("page", "1"))
	perPage, _ := strconv.Atoi(c.Query("per_page", "50"))
	page, perPage = pagination.Normalize(page, perPage)
	rows, total, counts, err := h.svc.List(service.ProspectListParams{
		Status: c.Query("status"), Query: c.Query("q"), Seller: c.Query("seller"), Page: page, PerPage: perPage,
	})
	if err != nil {
		return prospectError(c, err)
	}

	// Lo que realmente se contrató, para las ya activadas.
	ids := []uint{}
	for _, p := range rows {
		if p.TenantID != nil {
			ids = append(ids, *p.TenantID)
		}
	}
	tenants, err := h.svc.TenantsByIDs(ids)
	if err != nil {
		return prospectError(c, err)
	}
	plans, err := h.svc.PlanNames(tenants)
	if err != nil {
		return prospectError(c, err)
	}
	subs, err := subsservice.CurrentByTenants(tenants)
	if err != nil {
		return prospectError(c, err)
	}
	real := make(map[uint]fiber.Map, len(tenants))
	for _, t := range tenants {
		m := fiber.Map{"tenant_id": t.ID, "name": t.Name, "slug": t.Slug, "rubro": t.Rubro, "plan_name": plans[t.ID]}
		if sub, ok := subs[t.ID]; ok {
			m["months"] = sub.BilledMonths
			m["bonus_months"] = sub.BonusMonths
		}
		real[t.ID] = m
	}

	out := make([]fiber.Map, 0, len(rows))
	for _, p := range rows {
		m := fiber.Map{"prospect": p}
		if p.TenantID != nil {
			m["activated_tenant"] = real[*p.TenantID]
		}
		out = append(out, m)
	}
	return c.JSON(fiber.Map{
		"data": out, "counts": counts, "page": page, "per_page": perPage,
		"total": total, "total_pages": pagination.TotalPages(total, perPage),
	})
}

// GET /api/superadmin/prospects/options
func (h *ProspectHandler) OptionsAPI(c fiber.Ctx) error {
	sellers, err := h.svc.Sellers()
	if err != nil {
		return prospectError(c, err)
	}
	plans, err := h.svc.Plans()
	if err != nil {
		return prospectError(c, err)
	}
	return c.JSON(fiber.Map{"sellers": sellers, "plans": plans})
}

// GET /api/superadmin/prospects/duplicates?document=&phone=&exclude_id=
func (h *ProspectHandler) DuplicatesAPI(c fiber.Ctx) error {
	exclude, _ := strconv.ParseUint(c.Query("exclude_id"), 10, 32)
	found, err := h.svc.Duplicates(c.Query("document"), c.Query("phone"), uint(exclude))
	if err != nil {
		return prospectError(c, err)
	}
	return c.JSON(fiber.Map{"data": found})
}

// GET /api/superadmin/prospects/:id
func (h *ProspectHandler) GetAPI(c fiber.Ctx) error {
	id, ok := prospectID(c)
	if !ok {
		return badRequest(c, "ID inválido")
	}
	p, err := h.svc.Get(id)
	if err != nil {
		return prospectError(c, err)
	}
	return c.JSON(fiber.Map{"prospect": p})
}

// POST /api/superadmin/prospects
func (h *ProspectHandler) CreateAPI(c fiber.Ctx) error {
	var in service.ProspectInput
	if err := c.Bind().JSON(&in); err != nil {
		return badRequest(c, "JSON inválido")
	}
	p, err := h.svc.Create(in, prospectActor(c))
	if err != nil {
		return prospectError(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"prospect": p})
}

// PUT /api/superadmin/prospects/:id
func (h *ProspectHandler) UpdateAPI(c fiber.Ctx) error {
	id, ok := prospectID(c)
	if !ok {
		return badRequest(c, "ID inválido")
	}
	var in service.ProspectInput
	if err := c.Bind().JSON(&in); err != nil {
		return badRequest(c, "JSON inválido")
	}
	p, err := h.svc.Update(id, in, prospectActor(c))
	if err != nil {
		return prospectError(c, err)
	}
	return c.JSON(fiber.Map{"prospect": p})
}

// POST /api/superadmin/prospects/:id/discard
func (h *ProspectHandler) DiscardAPI(c fiber.Ctx) error {
	id, ok := prospectID(c)
	if !ok {
		return badRequest(c, "ID inválido")
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := c.Bind().JSON(&in); err != nil {
		return badRequest(c, "JSON inválido")
	}
	if err := h.svc.Discard(id, in.Reason); err != nil {
		return prospectError(c, err)
	}
	return c.JSON(fiber.Map{"success": true})
}

// POST /api/superadmin/prospects/:id/restore
func (h *ProspectHandler) RestoreAPI(c fiber.Ctx) error {
	id, ok := prospectID(c)
	if !ok {
		return badRequest(c, "ID inválido")
	}
	if err := h.svc.Restore(id); err != nil {
		return prospectError(c, err)
	}
	return c.JSON(fiber.Map{"success": true})
}

// POST /api/superadmin/prospects/:id/activate — crea la empresa; responde como POST /tenants.
func (h *ProspectHandler) ActivateAPI(c fiber.Ctx) error {
	id, ok := prospectID(c)
	if !ok {
		return badRequest(c, "ID inválido")
	}
	var in service.ActivateInput
	if err := c.Bind().JSON(&in); err != nil {
		return badRequest(c, "JSON inválido")
	}
	tenant, err := h.svc.Activate(id, in, prospectActor(c))
	if err != nil {
		// Los errores de crear la empresa (RUC repetido, subdominio…) son del formulario.
		if errors.Is(err, service.ErrProspectNotFound) || errors.Is(err, service.ErrProspectState) {
			return prospectError(c, err)
		}
		return badRequest(c, err.Error())
	}
	database.WriteAuditLog(&database.AuditLog{
		TenantID: tenant.ID, UserID: prospectActor(c).ID, Action: "prospect_activate",
		Entity: "prospect", EntityID: id, IPAddress: c.IP(),
	})
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"success":       true,
		"data":          enrichTenantMap(tenant),
		"billing_cycle": saas.PendingCycleForTenant(tenant.ID),
	})
}
