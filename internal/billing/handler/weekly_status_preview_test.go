package handler

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v3"
	"gorm.io/gorm"

	"tukifac/pkg/middleware"
)

// Aviso semanal: la «vista previa» que el superadmin activa por tenant lo muestra fuera de viernes, pero NO altera la
// regla automática (viernes 18:00 → domingo, todo aceptado, para todos los tenants).

func weeklyTestDB(t *testing.T, name string, billing ...string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", name)), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE tenant_document_series (id INTEGER PRIMARY KEY, sunat_code TEXT)`,
		`CREATE TABLE tenant_sales (id INTEGER PRIMARY KEY AUTOINCREMENT, series_id INTEGER, issue_date DATETIME, total REAL, status TEXT, billing_status TEXT, deleted_at DATETIME)`,
		`CREATE TABLE tenant_despatches (id INTEGER PRIMARY KEY AUTOINCREMENT, series_id INTEGER, issue_date DATETIME, status TEXT)`,
		`INSERT INTO tenant_document_series (id, sunat_code) VALUES (1, '01')`,
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, b := range billing {
		if err := db.Exec(`INSERT INTO tenant_sales (series_id, issue_date, total, status, billing_status) VALUES (1, '2026-12-08 10:00:00', 10, 'paid', ?)`, b).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func weeklyStatus(t *testing.T, db *gorm.DB, now time.Time, until *time.Time, perms ...string) map[string]any {
	t.Helper()
	prevNow, prevUntil := weeklyStatusNow, weeklyPreviewUntil
	defer func() { weeklyStatusNow, weeklyPreviewUntil = prevNow, prevUntil }()
	weeklyStatusNow = func() time.Time { return now }
	weeklyPreviewUntil = func(fiber.Ctx) *time.Time { return until }

	app := fiber.New()
	app.Get("/s", func(c fiber.Ctx) error {
		c.Locals("tenant_claims", &middleware.TenantClaims{TenantID: 1, Permissions: perms})
		c.Locals("tenantDB", db)
		return (&BillingHandler{}).WeeklySunatStatusAPI(c)
	})
	resp, err := app.Test(httptest.NewRequest("GET", "/s", nil))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestWeeklyStatus_VistaPrevia(t *testing.T) {
	lima := time.FixedZone("Lima", -5*3600)
	jueves := time.Date(2026, 12, 10, 11, 0, 0, 0, lima)
	viernes := time.Date(2026, 12, 11, 19, 0, 0, 0, lima)
	manana := jueves.Add(24 * time.Hour)
	ayer := jueves.Add(-24 * time.Hour)

	t.Run("jueves sin vista previa: no se muestra", func(t *testing.T) {
		r := weeklyStatus(t, weeklyTestDB(t, "wk1", "accepted"), jueves, nil, "billing.view")
		if r["show"] != false {
			t.Fatalf("no debía mostrarse: %v", r)
		}
	})
	t.Run("jueves con vista previa activa: se muestra con id de vista previa", func(t *testing.T) {
		r := weeklyStatus(t, weeklyTestDB(t, "wk2", "accepted"), jueves, &manana, "billing.view")
		if r["show"] != true || r["preview"] != true {
			t.Fatalf("debía mostrarse como vista previa: %v", r)
		}
		if w, _ := r["week"].(string); len(w) < 9 || w[:8] != "preview-" {
			t.Fatalf("el id debe ser de vista previa, no el de la semana: %v", r["week"])
		}
	})
	t.Run("vista previa muestra aunque haya comprobantes sin aceptar", func(t *testing.T) {
		r := weeklyStatus(t, weeklyTestDB(t, "wk3", "accepted", "rejected"), jueves, &manana, "billing.view")
		if r["show"] != true {
			t.Fatalf("la vista previa no depende del estado: %v", r)
		}
	})
	t.Run("vista previa vencida: no se muestra", func(t *testing.T) {
		r := weeklyStatus(t, weeklyTestDB(t, "wk4", "accepted"), jueves, &ayer, "billing.view")
		if r["show"] != false {
			t.Fatalf("vencida: %v", r)
		}
	})
	t.Run("vista previa no da el aviso a quien no ve comprobantes", func(t *testing.T) {
		r := weeklyStatus(t, weeklyTestDB(t, "wk5", "accepted"), jueves, &manana, "products.view")
		if r["show"] != false {
			t.Fatalf("sin permiso: %v", r)
		}
	})
	t.Run("viernes automático sin vista previa: se muestra con el id de la semana real", func(t *testing.T) {
		r := weeklyStatus(t, weeklyTestDB(t, "wk6", "accepted"), viernes, nil, "billing.view")
		if r["show"] != true || r["week"] != "2026-W50" || r["preview"] != nil {
			t.Fatalf("el aviso automático debía salir normal: %v", r)
		}
	})
	t.Run("viernes automático con un comprobante rechazado: no se muestra (regla intacta)", func(t *testing.T) {
		r := weeklyStatus(t, weeklyTestDB(t, "wk7", "accepted", "rejected"), viernes, nil, "billing.view")
		if r["show"] != false {
			t.Fatalf("regla automática alterada: %v", r)
		}
	})
}
