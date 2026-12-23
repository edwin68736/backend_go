package service

import (
	"strings"
	"testing"
	"time"

	"tukifac/pkg/database"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestSanitizeHTML_bloqueaXSS(t *testing.T) {
	casos := map[string]string{
		"script":     `<p>hola</p><script>alert(1)</script>`,
		"onerror":    `<img src=x onerror=alert(1)>`,
		"onclick":    `<a href="https://a.com" onclick="alert(1)">x</a>`,
		"javascript": `<a href="javascript:alert(1)">x</a>`,
		"jsmayus":    `<a href="JaVaScRiPt:alert(1)">x</a>`,
		"data":       `<a href="data:text/html;base64,PHNjcmlwdD4=">x</a>`,
		"iframe":     `<iframe src="https://evil.com"></iframe>`,
		"svg":        `<svg onload=alert(1)></svg>`,
		"styleexpr":  `<span style="background:url(javascript:alert(1))">x</span>`,
		"styleurl":   `<span style="color:red;background-image:url(http://evil/x.png)">x</span>`,
		"object":     `<object data="x"></object><embed src="x">`,
	}
	for name, in := range casos {
		out := strings.ToLower(SanitizeHTML(in))
		for _, bad := range []string{"<script", "onerror", "onclick", "onload", "javascript:", "data:", "<iframe", "<svg", "url(", "<img", "<object", "<embed"} {
			if strings.Contains(out, bad) {
				t.Errorf("%s: la salida conserva %q: %s", name, bad, out)
			}
		}
	}
}

func TestSanitizeHTML_conservaLoPermitido(t *testing.T) {
	out := SanitizeHTML(`<h2 style="color:#c00;text-align:center">¡Feliz Navidad!</h2><p>Con <strong>cariño</strong> <a href="https://tukifac.com/x">visítanos</a> o <a href="mailto:a@b.com">escríbenos</a></p>`)
	for _, want := range []string{"<h2", "color: #c00", "<strong>", `href="https://tukifac.com/x"`, "mailto:a@b.com"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en %s", want, out)
		}
	}
	if !strings.Contains(out, `target="_blank"`) || !strings.Contains(out, "noopener") || !strings.Contains(out, "noreferrer") {
		t.Errorf("enlace externo sin target/rel seguros: %s", out)
	}
}

func testSvc(t *testing.T) *Service {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	if err != nil {
		t.Skip("sqlite no disponible: " + err.Error())
	}
	if err := db.AutoMigrate(&database.Announcement{}); err != nil {
		t.Fatal(err)
	}
	invalidateCache()
	return New(db)
}

func TestVigencia_ProductoYRevision(t *testing.T) {
	s := testSvc(t)
	now := time.Now()
	a, err := s.Create(Input{Title: "Navidad", Body: "<p>Feliz</p>", Product: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Active("tukifac", now) != nil {
		t.Fatal("un aviso nuevo debe nacer inactivo")
	}
	if _, err := s.SetActive(a.ID, true, 1); err != nil {
		t.Fatal(err)
	}
	if v := s.Active("tukichef", now); v == nil || v.Revision != 1 {
		t.Fatalf("debe verse en tukichef: %+v", v)
	}
	// Solo tukifac: tukichef deja de verlo.
	if _, err := s.Update(a.ID, Input{Title: "Navidad", Body: "<p>Feliz</p>", Product: "tukifac"}); err != nil {
		t.Fatal(err)
	}
	if s.Active("tukichef", now) != nil {
		t.Fatal("tukichef no debe ver un aviso solo de tukifac")
	}
	if v := s.Active("tukifac", now); v == nil || v.Revision != 1 {
		t.Fatalf("cambiar destinatario no sube revisión: %+v", v)
	}
	// Cambiar el contenido sube la revisión.
	if _, err := s.Update(a.ID, Input{Title: "Navidad", Body: "<p>Feliz 2027</p>", Product: "tukifac"}); err != nil {
		t.Fatal(err)
	}
	if v := s.Active("tukifac", now); v == nil || v.Revision != 2 {
		t.Fatalf("editar contenido debe subir revisión: %+v", v)
	}
	// Vencido por vigencia.
	past := now.Add(-time.Hour)
	if _, err := s.Update(a.ID, Input{Title: "Navidad", Body: "<p>Feliz 2027</p>", Product: "tukifac", EndsAt: &past, StartsAt: ptr(now.Add(-2 * time.Hour))}); err != nil {
		t.Fatal(err)
	}
	if s.Active("tukifac", now) != nil {
		t.Fatal("un aviso vencido no debe mostrarse")
	}
	// Desactivar.
	_, _ = s.Update(a.ID, Input{Title: "Navidad", Body: "<p>Feliz 2027</p>", Product: "tukifac"})
	if s.Active("tukifac", now) == nil {
		t.Fatal("sin vigencia debe verse")
	}
	_, _ = s.SetActive(a.ID, false, 1)
	if s.Active("tukifac", now) != nil {
		t.Fatal("desactivado no debe mostrarse")
	}
}

func TestValidacion(t *testing.T) {
	s := testSvc(t)
	for name, in := range map[string]Input{
		"sin título":        {Title: " ", Body: "<p>x</p>"},
		"cuerpo vacío":      {Title: "t", Body: "<script>alert(1)</script>"},
		"producto malo":     {Title: "t", Body: "<p>x</p>", Product: "otro"},
		"vigencia al revés": {Title: "t", Body: "<p>x</p>", StartsAt: ptr(time.Now()), EndsAt: ptr(time.Now().Add(-time.Hour))},
	} {
		if _, err := s.Create(in); err == nil {
			t.Errorf("%s: debía rechazarse", name)
		}
	}
}

func ptr(t time.Time) *time.Time { return &t }
