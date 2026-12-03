package handler

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"tukifac/pkg/database"
	"tukifac/pkg/middleware"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v3"
	"gorm.io/gorm"
)

// appWithPerms monta las rutas de direcciones con las MISMAS barreras que internal/contacts/routes.go (RequireContactsAccess
// view/edit) y un usuario con los permisos dados.
func appWithPerms(t *testing.T, db *gorm.DB, perms ...string) *fiber.App {
	t.Helper()
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals("tenantDB", db)
		c.Locals("tenant_claims", &middleware.TenantClaims{Permissions: perms})
		return c.Next()
	})
	h := NewContactHandler()
	view, edit := middleware.RequireContactsAccess("view"), middleware.RequireContactsAccess("edit")
	app.Get("/contacts/:id/addresses", view, h.ListAddressesAPI)
	app.Post("/contacts/:id/addresses", edit, h.AddAddressAPI)
	app.Put("/contacts/:id/addresses/:addressId", edit, h.UpdateAddressAPI)
	app.Patch("/contacts/:id/addresses/:addressId/primary", edit, h.SetPrimaryAddressAPI)
	app.Delete("/contacts/:id/addresses/:addressId", edit, h.DeleteAddressAPI)
	app.Get("/contacts/:id", view, h.GetAPI)
	app.Put("/contacts/:id", edit, h.UpdateAPI)
	return app
}

func call(t *testing.T, app *fiber.App, method, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

func TestAddressEndpoints_FlujoYPermisos(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&database.TenantContact{}, &database.TenantContactPerson{}, &database.TenantContactAddress{}); err != nil {
		t.Fatal(err)
	}
	cust := database.TenantContact{Type: "customer", DocType: "6", DocNumber: "20100070970", BusinessName: "CLI", Active: true}
	sup := database.TenantContact{Type: "supplier", DocType: "6", DocNumber: "20131312955", BusinessName: "PROV", Active: true}
	db.Create(&cust)
	db.Create(&sup)
	editor := appWithPerms(t, db, "customers.view", "customers.edit")
	viewer := appWithPerms(t, db, "customers.view")
	none := appWithPerms(t, db)
	ok := func(code int, want int, what string) {
		t.Helper()
		if code != want {
			t.Fatalf("%s: HTTP %d, esperaba %d", what, code, want)
		}
	}

	code, out := call(t, editor, "POST", "/contacts/1/addresses", `{"label":"Casa","address":"Av. Uno 1","ubigeo":"150101"}`)
	ok(code, 201, "alta")
	first := uint(out["data"].(map[string]any)["id"].(float64))
	code, out = call(t, editor, "POST", "/contacts/1/addresses", `{"label":"Depósito","address":"Jr. Dos 2","ubigeo":"150102","is_primary":true}`)
	ok(code, 201, "segunda como principal")
	second := uint(out["data"].(map[string]any)["id"].(float64))

	code, out = call(t, viewer, "GET", "/contacts/1/addresses", "")
	ok(code, 200, "listar con solo view")
	list := out["data"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["address"] != "Jr. Dos 2" || list[0].(map[string]any)["is_primary"] != true {
		t.Fatalf("lista (principal primero): %v", list)
	}
	code, out = call(t, viewer, "GET", "/contacts/1", "")
	ok(code, 200, "ficha")
	if got := out["data"].(map[string]any)["addresses"].([]any); len(got) != 2 {
		t.Fatalf("la ficha debe traer las direcciones: %v", got)
	}

	ok2, _ := call(t, viewer, "POST", "/contacts/1/addresses", `{"address":"x"}`)
	ok(ok2, 403, "alta con solo view")
	ok2, _ = call(t, none, "GET", "/contacts/1/addresses", "")
	ok(ok2, 403, "listar sin permisos")
	ok2, _ = call(t, editor, "GET", "/contacts/2/addresses", "")
	ok(ok2, 403, "proveedor con permisos solo de clientes")
	ok2, _ = call(t, editor, "POST", "/contacts/2/addresses", `{"address":"x"}`)
	ok(ok2, 403, "alta en proveedor sin suppliers.edit")
	ok2, _ = call(t, editor, "GET", "/contacts/99/addresses", "")
	ok(ok2, 404, "contacto inexistente")
	ok2, _ = call(t, editor, "POST", "/contacts/1/addresses", `{"address":"x","ubigeo":"12"}`)
	ok(ok2, 400, "ubigeo inválido")

	code, _ = call(t, editor, "PATCH", "/contacts/1/addresses/"+itoa(first)+"/primary", "")
	ok(code, 200, "marcar principal")
	code, _ = call(t, editor, "PUT", "/contacts/1/addresses/"+itoa(second), `{"label":"Depósito","address":"Jr. Dos 2 (b)","ubigeo":"150102"}`)
	ok(code, 200, "editar")
	code, _ = call(t, editor, "PUT", "/contacts/1/addresses/9999", `{"address":"x"}`)
	ok(code, 404, "editar inexistente")

	// PUT del contacto SIN el campo addresses (app antigua): solo toca la principal.
	code, _ = call(t, editor, "PUT", "/contacts/1", `{"type":"customer","doc_type":"6","doc_number":"20100070970","business_name":"CLI","address":"Av. Uno 99","ubigeo":"150101"}`)
	ok(code, 200, "contacto sin addresses")
	var rows []database.TenantContactAddress
	db.Where("contact_id = 1").Order("id").Find(&rows)
	if len(rows) != 2 || rows[0].Address != "Av. Uno 99" || !rows[0].IsPrimary || rows[1].Address != "Jr. Dos 2 (b)" {
		t.Fatalf("app antigua: %+v", rows)
	}
	// PUT con addresses: [] las quita todas; con la lista, la reemplaza.
	code, _ = call(t, editor, "PUT", "/contacts/1", `{"type":"customer","doc_type":"6","doc_number":"20100070970","business_name":"CLI","addresses":[]}`)
	ok(code, 200, "addresses vacío")
	db.Where("contact_id = 1").Find(&rows)
	if len(rows) != 0 {
		t.Fatalf("addresses [] debía quitar todas: %+v", rows)
	}
	code, _ = call(t, editor, "PUT", "/contacts/1", `{"type":"customer","doc_type":"6","doc_number":"20100070970","business_name":"CLI","addresses":[{"label":"A","address":"Dir A","ubigeo":"150101"},{"label":"B","address":"Dir B","is_primary":true}]}`)
	ok(code, 200, "addresses con lista")
	db.Where("contact_id = 1").Order("id").Find(&rows)
	if len(rows) != 2 || rows[1].Address != "Dir B" || !rows[1].IsPrimary || rows[0].IsPrimary {
		t.Fatalf("lista: %+v", rows)
	}
	code, _ = call(t, editor, "DELETE", "/contacts/1/addresses/"+itoa(rows[1].ID), "")
	ok(code, 200, "borrar principal")
	var c database.TenantContact
	db.First(&c, 1)
	if c.Address != "Dir A" || c.Ubigeo != "150101" {
		t.Fatalf("espejo tras borrar la principal: %q %q", c.Address, c.Ubigeo)
	}
}

func itoa(n uint) string {
	b, _ := json.Marshal(n)
	return string(b)
}
