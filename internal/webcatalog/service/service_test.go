package service

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	ecommerce "tukifac/internal/ecommerce/service"
	"tukifac/pkg/database"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func testService(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "c.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&database.EquipProduct{}, &database.EquipCombo{}, &database.EquipComboItem{},
		&database.WebCatalogCategory{}, &database.WebCatalogItem{}, &database.WebCatalogSettings{},
		&database.SaasPlan{}, &database.SaasPlanCycle{}, &database.SaasPlanModule{}, &database.SaasModule{}); err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	prev := database.CentralDB
	database.CentralDB = db // los planes se leen como los lee la renovación del tenant
	t.Cleanup(func() { database.CentralDB = prev })
	return New(db), db
}

func ptr[T any](v T) *T { return &v }

func TestPublicOnlyShowsMarkedActiveProducts(t *testing.T) {
	s, db := testService(t)
	printer := database.EquipProduct{Code: "IMP80", Name: "Impresora 80mm", Notes: "costo interno", ReferencePrice: 270, Active: true}
	hidden := database.EquipProduct{Code: "LEC1", Name: "Lector", ReferencePrice: 110, Active: true}
	noPrice := database.EquipProduct{Code: "SINP", Name: "Sin precio", Active: true}
	for _, p := range []*database.EquipProduct{&printer, &hidden, &noPrice} {
		if err := db.Create(p).Error; err != nil {
			t.Fatal(err)
		}
	}
	combo := database.EquipCombo{Code: "C1", Name: "Combo POS", ReferencePrice: 400, Active: true}
	if err := db.Create(&combo).Error; err != nil {
		t.Fatal(err)
	}
	cat, err := s.SaveCategory(0, "Impresoras", 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Save("product", printer.ID, ItemInput{Visible: ptr(true), CategoryID: &cat.ID}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Save("product", noPrice.ID, ItemInput{Visible: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Save("combo", combo.ID, ItemInput{Visible: ptr(true), Price: ptr(385.0), OldPrice: ptr(420.0), Featured: ptr(true)}); err != nil {
		t.Fatal(err)
	}

	out, err := s.Public()
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Products) != 2 {
		t.Fatalf("productos publicados = %d, esperado 2", len(out.Products))
	}
	if out.Products[0].Name != "Combo POS" || out.Products[0].Price != 385 || out.Products[0].OldPrice != 420 {
		t.Fatalf("el destacado debe ir primero con su precio web: %+v", out.Products[0])
	}
	if out.Products[1].Price != 270 {
		t.Fatalf("sin precio web debe usar el de referencia: %+v", out.Products[1])
	}
	if len(out.Categories) != 1 {
		t.Fatalf("categorías = %+v", out.Categories)
	}
	raw, _ := json.Marshal(out)
	for _, secret := range []string{"costo interno", "IMP80", "stock", "Lector"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("la vitrina filtra %q: %s", secret, raw)
		}
	}

	// Desactivar el producto en equipos lo saca de la web sin tocar la ficha.
	db.Model(&printer).Update("active", false)
	if out, _ = s.Public(); len(out.Products) != 1 || len(out.Categories) != 0 {
		t.Fatalf("un producto inactivo no debe publicarse: %+v", out)
	}
}

func TestImagesAndCategories(t *testing.T) {
	s, db := testService(t)
	p := database.EquipProduct{Code: "A", Name: "A", ReferencePrice: 1, Active: true}
	db.Create(&p)

	if _, _, err := s.Save("product", 999, ItemInput{Visible: ptr(true)}); err == nil {
		t.Fatal("un producto inexistente debe rechazarse")
	}
	for _, u := range []string{"/a", "/b"} {
		if _, err := s.AddImage("product", p.ID, u); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.Save("product", p.ID, ItemInput{Images: &[]string{"/otra"}}); err == nil {
		t.Fatal("no se pueden inyectar URLs ajenas")
	}
	it, removed, err := s.Save("product", p.ID, ItemInput{Images: &[]string{"/b"}})
	if err != nil || len(removed) != 1 || removed[0] != "/a" || len(it.Images) != 1 {
		t.Fatalf("quitar foto: %v %v %v", it.Images, removed, err)
	}

	cat, _ := s.SaveCategory(0, "Papel", 0, nil)
	if _, err := s.SaveCategory(0, "papel", 0, nil); err == nil {
		t.Fatal("categoría duplicada")
	}
	s.Save("product", p.ID, ItemInput{CategoryID: &cat.ID})
	if err := s.DeleteCategory(cat.ID); err != nil {
		t.Fatal(err)
	}
	rows, _ := s.List()
	if rows[0].CategoryID != nil {
		t.Fatal("al borrar la categoría el producto queda sin ella")
	}

}

func TestStoreConfig(t *testing.T) {
	s, _ := testService(t)
	cfg, err := s.Store()
	if err != nil || cfg.StoreName != "Tukifac" || cfg.PrimaryColor == "" {
		t.Fatalf("valores por defecto: %+v %v", cfg, err)
	}
	cfg.WhatsApp = "916 996 847"
	cfg.PaymentMethods = []ecommerce.PaymentMethod{{Type: "yape", Enabled: true}, {Type: "plin"}}
	cfg.Banners = []Banner{{ImageURL: ImageURLBase + "a.webp", Active: true}, {ImageURL: ImageURLBase + "b.webp"}}
	cfg.NoticeMessage = "oculto"
	saved, _, err := s.SaveStore(cfg)
	if err != nil || saved.WhatsApp != "51916996847" {
		t.Fatalf("guardar: %q %v", saved.WhatsApp, err)
	}
	pub, _ := s.Public()
	if len(pub.Store.PaymentMethods) != 1 || len(pub.Store.Banners) != 1 || pub.Store.NoticeMessage != "" {
		t.Fatalf("la vitrina no debe mostrar lo desactivado: %+v", pub.Store)
	}

	for name, mutate := range map[string]func(*StoreConfig){
		"enlace javascript": func(c *StoreConfig) { c.Banners[0].LinkURL = "javascript:alert(1)" },
		"imagen ajena":      func(c *StoreConfig) { c.LogoURL = "https://otro.sitio/x.png" },
		"ruta con ..":       func(c *StoreConfig) { c.BackgroundImageURL = ImageURLBase + "../x.png" },
		"color":             func(c *StoreConfig) { c.PrimaryColor = "red;}" },
	} {
		bad := saved
		bad.Banners = append([]Banner{}, saved.Banners...)
		mutate(&bad)
		if _, _, err := s.SaveStore(bad); err == nil {
			t.Fatalf("debe rechazarse: %s", name)
		}
	}

	saved.Banners = saved.Banners[:1]
	saved.Disabled = true
	_, removed, err := s.SaveStore(saved)
	if err != nil || len(removed) != 1 || removed[0] != ImageURLBase+"b.webp" {
		t.Fatalf("imágenes a borrar: %v %v", removed, err)
	}
	if pub, _ = s.Public(); !pub.Store.Disabled || len(pub.Products) != 0 {
		t.Fatal("tienda desactivada no publica productos")
	}
}

func TestPublicPlansComeFromSaasPlans(t *testing.T) {
	s, db := testService(t)
	free := database.SaasPlan{Name: "GRATIS", Price: 0, Active: true}
	pro := database.SaasPlan{Name: "PREMIUM", Price: 100, Active: true, IsUnlimitedDocuments: true, MonthlyDocumentsLimit: 50, MaxUsers: 3}
	basic := database.SaasPlan{Name: "BASICO", Price: 40, Active: true, MonthlyDocumentsLimit: 200}
	for _, p := range []*database.SaasPlan{&free, &pro, &basic} {
		if err := db.Create(p).Error; err != nil {
			t.Fatal(err)
		}
	}
	db.Create(&database.SaasPlanCycle{PlanID: pro.ID, Months: 12, DiscountType: "percent", DiscountValue: 20, Enabled: true})
	db.Create(&database.SaasModule{Key: "billing", Name: "Facturación (SUNAT)", Implemented: true})
	db.Create(&database.SaasPlanModule{PlanID: pro.ID, ModuleKey: "billing"})

	out, err := s.Public()
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Plans) != 2 || out.Plans[0].Name != "BASICO" || out.Plans[0].Documents != 200 {
		t.Fatalf("planes de pago, del más barato al más caro: %+v", out.Plans)
	}
	got := out.Plans[1]
	if got.Documents != 0 || !got.Unlimited || got.Users != 3 || len(got.Modules) != 1 || got.Modules[0] != "Facturación" {
		t.Fatalf("topes y módulos: %+v", got)
	}
	var year PublicCycle
	for _, c := range got.Cycles {
		if c.Months == 12 {
			year = c
		}
	}
	if year.Gross != 1200 || year.Total != 960 {
		t.Fatalf("importe anual con su descuento: %+v", got.Cycles)
	}

	cfg, err := s.Store()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.FAQs) == 0 {
		t.Fatal("debe traer preguntas frecuentes por defecto")
	}
	cfg.Disabled = true
	cfg.LandingPlans = []LandingPlan{{PlanID: basic.ID, Hidden: true}, {PlanID: pro.ID, Highlight: true, Features: []string{" Soporte ", ""}}}
	cfg.FAQs = []FAQ{}
	if _, _, err := s.SaveStore(cfg); err != nil {
		t.Fatal(err)
	}
	out, err = s.Public()
	if err != nil {
		t.Fatal(err)
	}
	// Apagar la tienda no apaga los planes de la portada.
	if len(out.Plans) != 1 || !out.Plans[0].Highlight || len(out.Plans[0].Features) != 1 || len(out.Store.FAQs) != 0 {
		t.Fatalf("ajustes de portada: %+v %+v", out.Plans, out.Store.FAQs)
	}
}
