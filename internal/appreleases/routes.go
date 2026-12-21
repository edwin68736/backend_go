// Package appreleases: versiones de las apps (Tukifac/Tukichef) que la central ofrece a los clientes.
package appreleases

import (
	"tukifac/internal/appreleases/handler"
	"tukifac/pkg/middleware"

	"github.com/gofiber/fiber/v3"
)

// RegisterRoutes monta /api/superadmin/app-releases/*. saAPI ya viene con SuperAdminAuthAPI().
func RegisterRoutes(saAPI fiber.Router) {
	h := handler.New()
	p := middleware.RequireSAPermission
	saAPI.Get("/app-releases", p("app_releases.view"), h.List)
	saAPI.Post("/app-releases", p("app_releases.manage"), h.Create)
	saAPI.Patch("/app-releases/:id", p("app_releases.manage"), h.Update)
	saAPI.Post("/app-releases/:id/publish", p("app_releases.manage"), h.Publish)
	saAPI.Post("/app-releases/:id/withdraw", p("app_releases.manage"), h.Withdraw)
	saAPI.Delete("/app-releases/:id", p("app_releases.delete"), h.Delete)
	saAPI.Get("/app-releases/:id/download", p("app_releases.view"), h.AdminDownload)
}

// RegisterPublicRoutes monta /api/public/app-releases/* (sin login ni tenant: la app consulta antes de iniciar sesión).
func RegisterPublicRoutes(api fiber.Router) {
	h := handler.New()
	api.Get("/public/app-releases/latest", h.PublicLatest)
	api.Get("/public/app-releases/tauri/:product/:target/:arch/:current", h.PublicTauriManifest)
	api.Get("/public/app-releases/:id/download", h.PublicDownload)
}
