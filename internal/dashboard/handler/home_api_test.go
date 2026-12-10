package handler

import (
	"math"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"

	"tukifac/pkg/middleware"
)

func homeScopeVia(t *testing.T, admin bool, self uint, query string) uint {
	t.Helper()
	app := fiber.New()
	var got uint
	app.Get("/x", func(c fiber.Ctx) error {
		if self != 0 {
			c.Locals("user_id", self)
		}
		c.Locals("is_branch_admin", admin)
		got = homeUserScope(c)
		return c.SendStatus(200)
	})
	if _, err := app.Test(httptest.NewRequest("GET", "/x"+query, nil)); err != nil {
		t.Fatal(err)
	}
	return got
}

// Inicio de un no administrador siempre sale acotado a SU usuario, aunque mande ?user_id= de otro.
func TestHomeUserScopeNonAdminIsAlwaysSelf(t *testing.T) {
	if got := homeScopeVia(t, false, 5, ""); got != 5 {
		t.Fatalf("no admin: %d", got)
	}
	if got := homeScopeVia(t, false, 5, "?user_id=9"); got != 5 {
		t.Fatalf("un no admin no puede elegir otro usuario: %d", got)
	}
}

// El administrador ve toda la empresa y Inicio NO acepta el selector de usuario (es del Dashboard).
func TestHomeUserScopeAdminSeesAllAndIgnoresUserID(t *testing.T) {
	if got := homeScopeVia(t, true, 1, ""); got != 0 {
		t.Fatalf("admin: %d", got)
	}
	if got := homeScopeVia(t, true, 1, "?user_id=7"); got != 0 {
		t.Fatalf("Inicio no acepta user_id: %d", got)
	}
}

func TestHomeUserScopeWithoutIdentityNeverFallsBackToEveryone(t *testing.T) {
	if got := homeScopeVia(t, false, 0, ""); got != math.MaxUint32 {
		t.Fatalf("sin identidad debe quedar acotado a un id imposible: %d", got)
	}
}

// Cada bloque de Inicio sale solo si el rol puede verlo; sin dashboard.view igual hay ventas.
func TestHomeVisibilityFollowsRolePermissions(t *testing.T) {
	cases := []struct {
		name  string
		perms []string
		want  homeVisibility
	}{
		{"vendedor sin dashboard.view", []string{"sales.pos", "sales.view"}, homeVisibility{Sales: true}},
		{"solo POS", []string{"sales.pos"}, homeVisibility{Sales: true}},
		{"comprador", []string{"purchases.view"}, homeVisibility{Purchases: true}},
		{"con ambos", []string{"sales.view", "purchases.view"}, homeVisibility{Sales: true, Purchases: true}},
		{"solo inventario", []string{"inventory.view", "dashboard.view"}, homeVisibility{}},
		{"módulo completo", []string{"sales.manage"}, homeVisibility{Sales: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := homeVisibilityFor(&middleware.TenantClaims{Permissions: tc.perms})
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
	if got := homeVisibilityFor(nil); got.Sales || got.Purchases {
		t.Fatalf("sin claims no se muestra nada: %+v", got)
	}
}
