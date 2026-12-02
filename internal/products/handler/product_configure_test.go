package handler

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"testing"

	"tukifac/pkg/database"
	"tukifac/pkg/database/tenantmigrations"
	"tukifac/pkg/middleware"
	"tukifac/pkg/productbranch"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v3"
	"gorm.io/gorm"
)

// GET /products/:id/configure: todo el modal del POS en un viaje. Fija el contrato que antes eran 4+N
// llamadas (producto, modifier-groups, sale-units, branch-prices por unidad).
func setupConfigure(t *testing.T) (*fiber.App, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.ApplyBaselineSchema(db); err != nil {
		t.Fatal(err)
	}
	if err := (tenantmigrations.V162ProductBranches{}).Up(db); err != nil {
		t.Fatal(err)
	}
	h := &ProductHandler{}
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals("tenantDB", db)
		c.Locals("user_id", uint(1))
		if c.Get("X-U") == "s2" {
			c.Locals("active_branch_id", uint(2))
			c.Locals("allowed_branch_ids", []uint{2})
			c.Locals("tenant_claims", &middleware.TenantClaims{RoleID: 2})
		} else {
			c.Locals("active_branch_id", uint(1))
			c.Locals("allowed_branch_ids", []uint{1})
			c.Locals("is_branch_admin", true)
			c.Locals("tenant_claims", &middleware.TenantClaims{RoleID: 1})
		}
		return c.Next()
	})
	app.Get("/products/:id", h.GetAPI)
	app.Get("/products/:id/configure", h.ConfigureAPI)
	return app, db
}

func getJSON(t *testing.T, app *fiber.App, url, user string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest("GET", url, nil)
	if user != "" {
		req.Header.Set("X-U", user)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return resp.StatusCode, out
}

func TestConfigureAPI_UnSoloViajeTraTodo(t *testing.T) {
	app, db := setupConfigure(t)
	p := database.TenantProduct{Name: "Combo prueba", Code: "P1", SalePrice: 10, Active: true, HasModifiers: true, HasVariants: true}
	if err := db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	linked := database.TenantModifierGroup{Name: "Salsas", Kind: "extra", MultiSelect: true, Active: true}
	other := database.TenantModifierGroup{Name: "Ajena", Kind: "extra", MultiSelect: true, Active: true}
	db.Create(&linked)
	db.Create(&other)
	db.Create(&database.TenantModifierOption{GroupID: linked.ID, Name: "Ají", ExtraPrice: 1, Active: true})
	db.Create(&database.TenantModifierOption{GroupID: linked.ID, Name: "Mayo", ExtraPrice: 2, Active: true})
	db.Create(&database.TenantModifierOption{GroupID: other.ID, Name: "X", Active: true})
	db.Create(&database.TenantProductModifierGroup{ProductID: p.ID, GroupID: linked.ID})
	db.Create(&database.TenantProductPresentation{ProductID: p.ID, Name: "Simple", SalePrice: 10, Active: true})
	db.Create(&database.TenantProductPresentation{ProductID: p.ID, Name: "Doble", SalePrice: 18, Active: true})
	u1 := database.TenantProductSaleUnit{ProductID: p.ID, Name: "Caja", ConversionFactor: 6, Price1: 55, Active: true}
	u2 := database.TenantProductSaleUnit{ProductID: p.ID, Name: "Paquete", ConversionFactor: 3, Price1: 30, Active: true}
	db.Create(&u1)
	db.Create(&u2)
	db.Create(&database.TenantProductSaleUnitBranchPrice{SaleUnitID: u1.ID, BranchID: 1, Price1: 50, Active: true})

	code, out := getJSON(t, app, fmt.Sprintf("/products/%d/configure?sale_units=1", p.ID), "")
	if code != 200 {
		t.Fatalf("status %d: %v", code, out)
	}
	groups, _ := out["modifier_groups"].([]any)
	if len(groups) != 1 {
		t.Fatalf("solo debe venir el grupo enlazado, vinieron %d", len(groups))
	}
	if opts, _ := groups[0].(map[string]any)["options"].([]any); len(opts) != 2 {
		t.Fatalf("el grupo debe traer sus 2 opciones, trajo %d", len(opts))
	}
	if pres, _ := out["presentations"].([]any); len(pres) != 2 {
		t.Fatalf("presentaciones: %d", len(pres))
	}
	if units, _ := out["sale_units"].([]any); len(units) != 2 {
		t.Fatalf("unidades de venta: %d", len(units))
	}
	bp, _ := out["sale_unit_branch_prices"].(map[string]any)
	if rows, _ := bp[fmt.Sprint(u1.ID)].([]any); len(rows) != 1 {
		t.Fatalf("la unidad 1 debe traer su precio de sucursal: %v", bp)
	}
	if rows, _ := bp[fmt.Sprint(u2.ID)].([]any); len(rows) != 0 {
		t.Fatalf("la unidad 2 no tiene override: %v", bp)
	}

	// Mismo contrato base que GET /products/:id.
	_, base := getJSON(t, app, fmt.Sprintf("/products/%d", p.ID), "")
	for _, k := range []string{"data", "modifier_group_ids", "presentations", "combo_groups", "branch_ids"} {
		a, _ := json.Marshal(base[k])
		b, _ := json.Marshal(out[k])
		if string(a) != string(b) {
			t.Fatalf("%s difiere de GET /products/:id:\n%s\n%s", k, a, b)
		}
	}

	// Sin sale_units=1 (Tukichef) no se consultan ni se devuelven.
	_, out2 := getJSON(t, app, fmt.Sprintf("/products/%d/configure", p.ID), "")
	if _, ok := out2["sale_units"]; ok {
		t.Fatal("sin sale_units=1 no debe venir sale_units")
	}
}

func TestConfigureAPI_RespetaVisibilidadPorSucursal(t *testing.T) {
	app, db := setupConfigure(t)
	p := database.TenantProduct{Name: "Solo S1", Code: "P2", SalePrice: 5, Active: true}
	db.Create(&p)
	if err := productbranch.Set(db, p.ID, []uint{1}); err != nil {
		t.Fatal(err)
	}
	if code, _ := getJSON(t, app, fmt.Sprintf("/products/%d/configure", p.ID), "s2"); code != 404 {
		t.Fatalf("un producto de otra sucursal debe dar 404, dio %d", code)
	}
	if code, _ := getJSON(t, app, fmt.Sprintf("/products/%d/configure", p.ID), ""); code != 200 {
		t.Fatalf("el admin lo ve, dio %d", code)
	}
}
