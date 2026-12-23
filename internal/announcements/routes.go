// Package announcements: avisos globales que la central muestra en un modal a los usuarios de los tenants.
package announcements

import (
	"tukifac/internal/announcements/handler"
	"tukifac/pkg/middleware"

	"github.com/gofiber/fiber/v3"
)

// RegisterRoutes monta /api/superadmin/announcements/*. saAPI ya viene con SuperAdminAuthAPI().
func RegisterRoutes(saAPI fiber.Router) {
	h := handler.New()
	p := middleware.RequireSAPermission
	saAPI.Get("/announcements", p("announcements.view"), h.List)
	saAPI.Post("/announcements/preview", p("announcements.view"), h.Preview)
	saAPI.Post("/announcements", p("announcements.manage"), h.Create)
	saAPI.Patch("/announcements/:id", p("announcements.manage"), h.Update)
	saAPI.Post("/announcements/:id/activate", p("announcements.manage"), h.Activate)
	saAPI.Post("/announcements/:id/deactivate", p("announcements.manage"), h.Deactivate)
	saAPI.Delete("/announcements/:id", p("announcements.delete"), h.Delete)
}
