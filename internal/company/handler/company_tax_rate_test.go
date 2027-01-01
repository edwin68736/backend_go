package handler

import (
	"net/http/httptest"
	"strings"
	"testing"

	"tukifac/pkg/database"
	"tukifac/pkg/tax"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v3"
	"gorm.io/gorm"
)

// La tasa de IGV solo se cambia desde el panel central: las apps siguen enviando tax_rate
// (y la pantalla SUNAT manda 18 cuando la empresa está en 15), pero no debe guardarse.
func TestTenantCannotChangeTaxRate(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&database.TenantCompanyConfig{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.TenantCompanyConfig{BusinessName: "ACME", RUC: "20123456789", TaxRate: 15}).Error; err != nil {
		t.Fatal(err)
	}

	h := &CompanyHandler{}
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals("tenantDB", db)
		return c.Next()
	})
	app.Put("/company/sunat", h.UpdateSunatAPI)
	app.Put("/company/config", h.UpdateConfigAPI)

	for path, body := range map[string]string{
		"/company/sunat":  `{"tax_rate":18,"igv_regime":"standard","tax_benefit_zone":true}`,
		"/company/config": `{"tax_rate":18,"trade_name":"Nuevo nombre"}`,
	} {
		req := httptest.NewRequest("PUT", path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != 200 {
			t.Fatalf("%s: estado %d", path, res.StatusCode)
		}
	}

	var cfg database.TenantCompanyConfig
	if err := db.First(&cfg).Error; err != nil {
		t.Fatal(err)
	}
	if cfg.TaxRate != 15 {
		t.Errorf("la tasa debe seguir en 15, quedó %v", cfg.TaxRate)
	}
	// El resto de lo enviado sí se guarda.
	if !cfg.TaxBenefitZone || cfg.TradeName != "Nuevo nombre" {
		t.Errorf("no se guardaron los demás campos: zona=%v nombre=%q", cfg.TaxBenefitZone, cfg.TradeName)
	}
	// La venta calcula con la tasa guardada.
	if got := tax.LoadFromDB(db).EffectiveRate("10"); got != 15 {
		t.Errorf("la venta debe calcular al 15, calcula al %v", got)
	}
}
