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

// Usuario que NO es administrador de sucursales: ve solo sus sucursales en precios por unidad y series.
func TestConfigureAPI_NoAdminSoloVeSusSucursales(t *testing.T) {
	app, db := setupConfigure(t)
	p := database.TenantProduct{Name: "Con series", Code: "P3", SalePrice: 100, Active: true, ManageSeries: true}
	db.Create(&p)
	u := database.TenantProductSaleUnit{ProductID: p.ID, Name: "Caja", ConversionFactor: 6, Price1: 55, Active: true}
	db.Create(&u)
	db.Create(&database.TenantProductSaleUnitBranchPrice{SaleUnitID: u.ID, BranchID: 1, Price1: 50, Active: true})
	db.Create(&database.TenantProductSaleUnitBranchPrice{SaleUnitID: u.ID, BranchID: 2, Price1: 52, Active: true})
	db.Create(&database.TenantProductSerial{ProductID: p.ID, BranchID: 1, Serial: "A1", Status: "available"})
	db.Create(&database.TenantProductSerial{ProductID: p.ID, BranchID: 2, Serial: "B1", Status: "available"})
	db.Create(&database.TenantProductSerial{ProductID: p.ID, BranchID: 2, Serial: "B2", Status: "available"})

	url := fmt.Sprintf("/products/%d/configure?sale_units=1", p.ID)
	code, out := getJSON(t, app, url, "s2")
	if code != 200 {
		t.Fatalf("status %d: %v", code, out)
	}
	bp, _ := out["sale_unit_branch_prices"].(map[string]any)
	rows, _ := bp[fmt.Sprint(u.ID)].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["branch_id"].(float64) != 2 {
		t.Fatalf("la sucursal 2 solo debe ver su precio: %v", rows)
	}
	if s, _ := out["serials"].([]any); len(s) != 2 {
		t.Fatalf("la sucursal 2 debe ver 2 series, vio %d", len(s))
	}

	// El administrador ve todo.
	_, adm := getJSON(t, app, url, "")
	if s, _ := adm["serials"].([]any); len(s) != 3 {
		t.Fatalf("admin debe ver 3 series, vio %d", len(s))
	}
	abp, _ := adm["sale_unit_branch_prices"].(map[string]any)
	if r, _ := abp[fmt.Sprint(u.ID)].([]any); len(r) != 2 {
		t.Fatalf("admin debe ver 2 precios, vio %d", len(r))
	}
}

// Sin has_modifiers no se devuelven extras; un producto sin series no trae la clave serials;
// opciones inactivas y grupos que no son «extra» quedan fuera.
func TestConfigureAPI_ExtrasYFiltros(t *testing.T) {
	app, db := setupConfigure(t)
	sin := database.TenantProduct{Name: "Sin extras", Code: "P4", SalePrice: 5, Active: true}
	db.Create(&sin)
	g := database.TenantModifierGroup{Name: "G", Kind: "extra", MultiSelect: true, Active: true}
	db.Create(&g)
	db.Create(&database.TenantProductModifierGroup{ProductID: sin.ID, GroupID: g.ID})
	_, out := getJSON(t, app, fmt.Sprintf("/products/%d/configure", sin.ID), "")
	if gs, _ := out["modifier_groups"].([]any); len(gs) != 0 {
		t.Fatalf("sin has_modifiers no debe traer grupos, trajo %d", len(gs))
	}
	if _, ok := out["serials"]; ok {
		t.Fatal("sin manage_series no debe traer serials")
	}

	con := database.TenantProduct{Name: "Con extras", Code: "P5", SalePrice: 5, Active: true, HasModifiers: true}
	db.Create(&con)
	ga := database.TenantModifierGroup{Name: "Activo", Kind: "extra", MultiSelect: true, Active: true}
	gi := database.TenantModifierGroup{Name: "Inactivo", Kind: "extra", MultiSelect: true, Active: true}
	db.Create(&ga)
	db.Create(&gi)
	db.Model(&gi).Update("active", false)
	db.Create(&database.TenantProductModifierGroup{ProductID: con.ID, GroupID: ga.ID})
	db.Create(&database.TenantProductModifierGroup{ProductID: con.ID, GroupID: gi.ID})
	db.Create(&database.TenantModifierOption{GroupID: ga.ID, Name: "Vivo", Active: true})
	off := database.TenantModifierOption{GroupID: ga.ID, Name: "Apagado", Active: true}
	db.Create(&off)
	db.Model(&off).Update("active", false)
	_, out = getJSON(t, app, fmt.Sprintf("/products/%d/configure", con.ID), "")
	gs, _ := out["modifier_groups"].([]any)
	if len(gs) != 1 {
		t.Fatalf("solo el grupo activo, vinieron %d", len(gs))
	}
	if opts, _ := gs[0].(map[string]any)["options"].([]any); len(opts) != 1 {
		t.Fatalf("solo la opción activa, vinieron %d", len(opts))
	}
}
