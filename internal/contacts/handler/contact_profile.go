package handler

import (
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"tukifac/internal/contacts/service"
	recservice "tukifac/internal/receivables/service"
	"tukifac/pkg/branch"
	"tukifac/pkg/middleware"

	"github.com/gofiber/fiber/v3"
	"gorm.io/gorm"
)

// DebtCurrency es la deuda directa pendiente del cliente en una moneda (no se mezclan monedas).
type DebtCurrency struct {
	Currency     string  `json:"currency"`
	DirectDue    float64 `json:"direct_due"`
	Overdue      float64 `json:"overdue"`
	CountOpen    int     `json:"count_open"`
	CountOverdue int     `json:"count_overdue"`
}

// DebtSummary es la sección «Deudas» del perfil. Sale de Cuentas por cobrar (misma regla de saldo que esa pantalla).
type DebtSummary struct {
	ByCurrency []DebtCurrency `json:"by_currency"`
	// TotalDuePEN: saldo directo equivalente en soles (cada documento a su TC); solo informativo.
	TotalDuePEN        float64    `json:"total_due_pen"`
	SpotPending        float64    `json:"spot_pending"`
	NextDueDate        *time.Time `json:"next_due_date,omitempty"`
	MaxDaysOverdue     int        `json:"max_days_overdue"`
	RateMissingCount   int64      `json:"rate_missing_count"`
	RateEstimatedCount int64      `json:"rate_estimated_count"`
}

// ProfileAccess dice qué secciones puede ver quien consulta (el frontend oculta el resto).
type ProfileAccess struct {
	Sales       bool `json:"sales"`
	Receivables bool `json:"receivables"`
	Collect     bool `json:"collect"`
}

func hasModule(claims *middleware.TenantClaims, name string) bool {
	if claims == nil {
		return false
	}
	for _, m := range claims.Modules {
		if m == name {
			return true
		}
	}
	return false
}

// GET /api/contacts/:id/profile?branch_id=
//
// Perfil de cliente: ficha + compras + deuda. Cada sección solo se calcula si el usuario tiene el permiso de ESA sección
// (sales.view / receivables.view): tener acceso al contacto no da acceso a sus montos. El personal de Tukichef (PIN) no
// trae permisos de tenant, así que solo recibe la ficha.
//
// Sucursal: el contacto es global del tenant, pero ventas y deuda son por sucursal. Sin branch_id se usa la sucursal activa
// (ResolveReadBranchFilter); branch_id=0 explícito en modo «todas las sucursales» consolida. La respuesta incluye branch_id
// para que la pantalla rotule qué se está viendo.
func (h *ContactHandler) ProfileAPI(c fiber.Ctx) error {
	id, err := strconv.ParseUint(c.Params("id"), 10, 32)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ID inválido"})
	}
	svc := service.NewContactService(db(c))
	contact, err := svc.GetForProfile(uint(id))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "No encontrado"})
	}
	if !middleware.ContactsScopeFrom(c).Allows(contactTypeOf(contact.Type), false) {
		return contactAccessError(c, fiber.StatusForbidden)
	}
	// Proveedor puro: este perfil es de cliente (las cuentas por pagar son otro módulo y no se mezclan).
	if contactTypeOf(contact.Type) == "supplier" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "El perfil está disponible solo para clientes"})
	}

	claims, _ := c.Locals("tenant_claims").(*middleware.TenantClaims)
	access := ProfileAccess{
		Sales:       hasModule(claims, "sales") && middleware.HasPermission(claims, "sales.view"),
		Receivables: hasModule(claims, "sales") && middleware.HasPermission(claims, "receivables.view"),
		Collect:     hasModule(claims, "sales") && middleware.HasPermission(claims, "receivables.collect"),
	}

	reqBranch, _ := strconv.ParseUint(c.Query("branch_id"), 10, 32)
	branchID := branch.ResolveReadBranchFilter(c, uint(reqBranch))

	resp := fiber.Map{
		"contact":   contact,
		"access":    access,
		"branch_id": branchID,
		"is_walkin": contact.IsDefaultWalkIn,
	}
	// «Cliente por defecto (Varios)» agrupa a todos los anónimos: un perfil con sus totales no tiene sentido.
	if contact.IsDefaultWalkIn {
		return c.JSON(fiber.Map{"data": resp})
	}

	if access.Sales {
		p, err := service.PurchasesFor(db(c), contact.ID, branchID)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		resp["purchases"] = p
	}
	if access.Receivables {
		d, err := debtFor(db(c), contact.ID, branchID)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		resp["debt"] = d
	}
	return c.JSON(fiber.Map{"data": resp})
}

func debtFor(tdb *gorm.DB, contactID uint, branchID uint) (*DebtSummary, error) {
	rs := recservice.NewReceivableService(tdb)
	stmt, err := rs.Statement(contactID, branchID)
	if err != nil {
		return nil, err
	}
	rows, _, err := rs.List(recservice.ListFilter{BranchID: branchID, ContactID: contactID, Status: "all", Page: 1, PageSize: 5000})
	if err != nil {
		return nil, err
	}
	return buildDebtSummary(stmt, rows, time.Now()), nil
}

// buildDebtSummary separado de la consulta para poder probar las reglas de vencido/próximo vencimiento sin base de datos.
func buildDebtSummary(stmt *recservice.StatementResult, rows []recservice.ReceivableRow, now time.Time) *DebtSummary {
	out := &DebtSummary{ByCurrency: []DebtCurrency{}}
	if stmt != nil {
		out.TotalDuePEN = stmt.TotalDue
		out.SpotPending = stmt.SpotPending
		out.RateMissingCount = stmt.RateMissingCount
		out.RateEstimatedCount = stmt.RateEstimatedCount
	}
	byCur := map[string]*DebtCurrency{}
	for _, r := range rows {
		if r.DirectDue <= 0 {
			continue
		}
		cur := strings.ToUpper(strings.TrimSpace(r.Currency))
		if cur == "" {
			cur = "PEN"
		}
		d := byCur[cur]
		if d == nil {
			d = &DebtCurrency{Currency: cur}
			byCur[cur] = d
		}
		d.DirectDue += r.DirectDue
		d.CountOpen++

		// Fecha de referencia del vencimiento: la próxima cuota abierta, o el vencimiento del documento.
		var due *time.Time
		if r.NextInstallmentDue != nil {
			due = r.NextInstallmentDue
		} else if r.DueDate != nil {
			due = r.DueDate
		}
		if r.IsOverdue {
			d.Overdue += r.DirectDue
			d.CountOverdue++
			if due != nil && now.After(*due) {
				if days := int(now.Sub(*due).Hours() / 24); days > out.MaxDaysOverdue {
					out.MaxDaysOverdue = days
				}
			}
		} else if due != nil && (out.NextDueDate == nil || due.Before(*out.NextDueDate)) {
			t := *due
			out.NextDueDate = &t
		}
	}
	for _, d := range byCur {
		d.DirectDue = round2(d.DirectDue)
		d.Overdue = round2(d.Overdue)
		out.ByCurrency = append(out.ByCurrency, *d)
	}
	sort.Slice(out.ByCurrency, func(i, j int) bool { return out.ByCurrency[i].Currency < out.ByCurrency[j].Currency })
	return out
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
