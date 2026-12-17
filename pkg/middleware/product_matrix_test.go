package middleware

import (
	"net/http/httptest"
	"testing"

	"tukifac/pkg/restaurantperm"

	"github.com/gofiber/fiber/v3"
)

func TestProductOfAndRestaurantSession(t *testing.T) {
	cases := []struct {
		name  string
		c     *TenantClaims
		prod  string
		rest  bool
		erpOK bool // puede pasar un path ERP-only
	}{
		{"erp con clave", &TenantClaims{AuthMethod: "pwd"}, ProdTukifac, false, true},
		{"admin entra a Tukichef con clave (staff admin)", &TenantClaims{AuthMethod: "pwd", EmployeeType: "admin", Prod: ProdTukifac}, ProdTukifac, true, true},
		{"operativo PIN", &TenantClaims{AuthMethod: "pin", EmployeeType: "cashier", Prod: ProdTukichef}, ProdTukichef, true, false},
		{"token viejo PIN sin prod", &TenantClaims{AuthMethod: "pin", EmployeeType: "waiter"}, ProdTukichef, true, true}, // compat: sin prod no se bloquea
		{"token viejo ERP sin prod", &TenantClaims{AuthMethod: "pwd"}, ProdTukifac, false, true},
	}
	for _, tc := range cases {
		if got := ProductOf(tc.c); got != tc.prod {
			t.Errorf("%s: ProductOf=%s quería %s", tc.name, got, tc.prod)
		}
		if got := IsRestaurantSession(tc.c); got != tc.rest {
			t.Errorf("%s: IsRestaurantSession=%v quería %v", tc.name, got, tc.rest)
		}
		if got := !productPathDenied(tc.c, "/api/users"); got != tc.erpOK {
			t.Errorf("%s: acceso a /api/users=%v quería %v", tc.name, got, tc.erpOK)
		}
	}
}

func TestProductPathDenied_onlyERPAdminPrefixes(t *testing.T) {
	op := &TenantClaims{Prod: ProdTukichef}
	denied := []string{"/api/users", "/api/users/3", "/api/roles", "/api/permissions", "/api/modules", "/api/accounting/ledger",
		"/api/fleet/drivers", "/api/ecommerce/orders", "/api/memberships", "/api/quotations", "/api/purchases", "/api/payables", "/api/receivables"}
	allowed := []string{"/api/restaurant/tables", "/api/sales", "/api/sales/9/payments", "/api/cashbank/session", "/api/products", "/api/contacts",
		"/api/inventory/stock", "/api/billing/series", "/api/company", "/api/session/modules", "/api/subscription", "/api/categories",
		"/api/usersettings", "/api/users-x"} // prefijo con guion/sufijo no debe coincidir
	for _, p := range denied {
		if !productPathDenied(op, p) {
			t.Errorf("%s debe denegarse al operativo", p)
		}
	}
	for _, p := range allowed {
		if productPathDenied(op, p) {
			t.Errorf("%s NO debe denegarse al operativo (lo usa Tukichef)", p)
		}
	}
}

// Matriz tipo de empleado × ruta compartida: fija el comportamiento de los puentes tras el refactor a IsRestaurantSession.
func TestBridgeMatrix_employeeTypes(t *testing.T) {
	type tc struct {
		et    string
		flags restaurantperm.StaffFlags
	}
	types := []tc{
		{"admin", restaurantperm.StaffFlags{}},
		{"supervisor", restaurantperm.StaffFlags{}},
		{"cashier", restaurantperm.StaffFlags{CanCharge: true}},
		{"cashier", restaurantperm.StaffFlags{CanCharge: false}},
		{"waiter", restaurantperm.StaffFlags{}},
		{"cook", restaurantperm.StaffFlags{}},
		{"driver", restaurantperm.StaffFlags{}},
	}
	// ruta → (clave Tukichef requerida por el puente)
	routes := []struct {
		name string
		mw   fiber.Handler
		key  string
	}{
		{"ventas crear", RequireSalesAccess("create"), restaurantperm.OrdersCharge},
		{"ventas anular", RequireSalesAccess("cancel"), restaurantperm.OrdersCancel},
		{"ventas ver", RequireSalesAccess("view"), restaurantperm.OrdersCharge},
	}
	for _, r := range routes {
		for _, x := range types {
			keys := restaurantperm.EmployeeTypeToKeys(x.et, x.flags)
			set := map[string]struct{}{}
			has := false
			for _, k := range keys {
				set[k] = struct{}{}
				if k == r.key {
					has = true
				}
			}
			if r.name == "ventas ver" { // ver: o.ch o c.v
				if _, ok := set[restaurantperm.CashView]; ok {
					has = true
				}
			}
			app := fiber.New()
			app.Use(func(c fiber.Ctx) error {
				c.Locals("tenant_claims", &TenantClaims{AuthMethod: "pin", EmployeeType: x.et, Prod: ProdTukichef, Permissions: []string{}})
				c.Locals(restaurantPermsLocal, set)
				return c.Next()
			})
			app.Get("/x", r.mw, func(c fiber.Ctx) error { return c.SendStatus(200) })
			resp, err := app.Test(httptest.NewRequest("GET", "/x", nil))
			if err != nil {
				t.Fatal(err)
			}
			if got := resp.StatusCode == 200; got != has {
				t.Errorf("%s con %s (cobra=%v): pasa=%v quería %v", r.name, x.et, x.flags.CanCharge, got, has)
			}
		}
	}
}
