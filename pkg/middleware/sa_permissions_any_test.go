package middleware

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
)

func TestRequireAnySAPermission(t *testing.T) {
	for name, tc := range map[string]struct {
		perms []string
		want  int
	}{
		"el primero":  {[]string{"planes.view"}, fiber.StatusOK},
		"el segundo":  {[]string{"prospectos.activate"}, fiber.StatusOK},
		"ninguno":     {[]string{"prospectos.manage"}, fiber.StatusForbidden},
		"sin permiso": {nil, fiber.StatusForbidden},
	} {
		app := fiber.New()
		app.Get("/x", func(c fiber.Ctx) error {
			c.Locals("sa_claims", &SuperAdminClaims{Role: "admin", Permissions: tc.perms})
			return c.Next()
		}, RequireAnySAPermission("planes.view", "prospectos.activate"), func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })
		res, err := app.Test(httptest.NewRequest("GET", "/x", nil))
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != tc.want {
			t.Errorf("%s: status %d, se esperaba %d", name, res.StatusCode, tc.want)
		}
	}
}
