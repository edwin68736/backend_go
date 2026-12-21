package handler_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tukifac/config"
	"tukifac/internal/appreleases"
	"tukifac/internal/appreleases/service"
	"tukifac/pkg/database"
	"tukifac/pkg/middleware"

	"github.com/glebarez/sqlite"
	"github.com/gofiber/fiber/v3"
	"gorm.io/gorm"
)

var testSig = base64.StdEncoding.EncodeToString([]byte("untrusted comment: signature from tauri secret key\nRUQabc\ntrusted comment: t\nxyz\n"))

func setup(t *testing.T) *fiber.App {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&database.AppRelease{}, &database.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	prev := database.CentralDB
	database.CentralDB = db
	t.Cleanup(func() { database.CentralDB = prev })
	prevCfg := config.AppConfig
	config.AppConfig = &config.Config{APIPublicURL: "https://api.example.test"}
	t.Cleanup(func() { config.AppConfig = prevCfg })
	// En Windows fasthttp puede mantener abierto un instante el archivo recién servido; en Linux (producción)
	// borrar un archivo abierto es válido. Por eso la limpieza de esta carpeta no falla el test.
	dir, _ := os.MkdirTemp("", "app-releases-test-")
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("APP_RELEASES_DIR", dir)

	app := fiber.New(fiber.Config{BodyLimit: 100 << 20})
	sa := app.Group("/api/superadmin", func(c fiber.Ctx) error {
		c.Locals("sa_user_id", uint(1))
		perms := []string{"app_releases.view", "app_releases.manage", "app_releases.delete"}
		if c.Get("X-Test-Perms") != "" { // simula un rol con permisos limitados
			perms = strings.Split(c.Get("X-Test-Perms"), ",")
		}
		c.Locals("sa_claims", &middleware.SuperAdminClaims{UserID: 1, Role: "admin", Type: "superadmin", Permissions: perms})
		return c.Next()
	})
	appreleases.RegisterRoutes(sa)
	appreleases.RegisterPublicRoutes(app.Group("/api"))
	return app
}

func upload(t *testing.T, app *fiber.App, fields map[string]string, installer []byte, sig string) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	if installer != nil {
		w, _ := mw.CreateFormFile("installer", "whatever.exe")
		_, _ = w.Write(installer)
	}
	if sig != "" {
		w, _ := mw.CreateFormFile("signature", "x.exe.sig")
		_, _ = w.Write([]byte(sig))
	}
	_ = mw.Close()
	req := httptest.NewRequest("POST", "/api/superadmin/app-releases", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, decode(t, resp)
}

func decode(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	b, _ := io.ReadAll(resp.Body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

func call(t *testing.T, app *fiber.App, method, path string, body string) (*http.Response, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode == 204 {
		return resp, nil
	}
	return resp, decode(t, resp)
}

func exe(size int) []byte {
	b := make([]byte, size)
	copy(b, "MZ")
	for i := 2; i < size; i++ {
		b[i] = byte(i % 251)
	}
	return b
}

func newWin(t *testing.T, app *fiber.App, version string, extra map[string]string) uint {
	t.Helper()
	f := map[string]string{"product": "tukifac", "platform": "windows", "version": version}
	for k, v := range extra {
		f[k] = v
	}
	code, out := upload(t, app, f, exe(3000), testSig)
	if code != 201 {
		t.Fatalf("create %s: %d %v", version, code, out)
	}
	return uint(out["data"].(map[string]any)["id"].(float64))
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{{"2.10.0", "2.9.9", 1}, {"2.5.0", "2.5.0", 0}, {"1.9.0", "2.0.0", -1}, {"v2.5.1", "2.5.0", 1}}
	for _, c := range cases {
		if got := service.CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("%s vs %s = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestUploadValidation(t *testing.T) {
	app := setup(t)
	base := map[string]string{"product": "tukifac", "platform": "windows", "version": "2.6.0"}
	if code, _ := upload(t, app, base, nil, testSig); code != 400 {
		t.Errorf("sin instalador: %d", code)
	}
	if code, _ := upload(t, app, base, exe(100), ""); code != 400 {
		t.Errorf("sin firma: %d", code)
	}
	if code, _ := upload(t, app, base, exe(100), "no es una firma"); code != 400 {
		t.Errorf("firma inválida: %d", code)
	}
	if code, _ := upload(t, app, base, []byte("esto no es un exe"), testSig); code != 400 {
		t.Errorf("sin cabecera MZ: %d", code)
	}
	bad := map[string]string{"product": "tukifac", "platform": "windows", "version": "2.6"}
	if code, _ := upload(t, app, bad, exe(100), testSig); code != 400 {
		t.Errorf("versión mal formada: %d", code)
	}
	// no debe quedar ningún .part ni archivo huérfano
	entries, _ := filepath.Glob(filepath.Join(service.ReleasesDir(), "*", "*", "*"))
	if len(entries) != 0 {
		t.Errorf("quedaron archivos huérfanos: %v", entries)
	}
	if code, _ := upload(t, app, base, exe(100), testSig); code != 201 {
		t.Fatalf("alta válida: %d", code)
	}
	if code, _ := upload(t, app, base, exe(100), testSig); code != 409 {
		t.Errorf("versión duplicada debería ser 409: %d", code)
	}
}

func TestLifecycleAndPublicEndpoints(t *testing.T) {
	app := setup(t)
	id1 := newWin(t, app, "2.5.0", nil)
	id2 := newWin(t, app, "2.6.0", map[string]string{"notes": "Mejoras de caja", "mandatory": "true"})

	// Borradores: nada público.
	if resp, _ := call(t, app, "GET", "/api/public/app-releases/tauri/tukifac/windows/x86_64/2.4.0", ""); resp.StatusCode != 204 {
		t.Errorf("manifiesto con solo borradores debe ser 204, fue %d", resp.StatusCode)
	}
	if resp, _ := call(t, app, "GET", fmt.Sprintf("/api/public/app-releases/%d/download", id1), ""); resp.StatusCode != 404 {
		t.Errorf("descarga de borrador debe ser 404, fue %d", resp.StatusCode)
	}

	for _, id := range []uint{id1, id2} {
		if resp, out := call(t, app, "POST", fmt.Sprintf("/api/superadmin/app-releases/%d/publish", id), ""); resp.StatusCode != 200 {
			t.Fatalf("publish %d: %v", id, out)
		}
	}

	// Manifiesto Tauri.
	resp, m := call(t, app, "GET", "/api/public/app-releases/tauri/tukifac/windows/x86_64/2.5.0", "")
	if resp.StatusCode != 200 || m["version"] != "2.6.0" || m["signature"] != testSig || m["notes"] == "" ||
		m["url"] != fmt.Sprintf("https://api.example.test/api/public/app-releases/%d/download", id2) || m["pub_date"] == "" {
		t.Fatalf("manifiesto: %d %v", resp.StatusCode, m)
	}
	if resp, _ := call(t, app, "GET", "/api/public/app-releases/tauri/tukifac/windows/x86_64/2.6.0", ""); resp.StatusCode != 204 {
		t.Errorf("al día debe ser 204, fue %d", resp.StatusCode)
	}
	if resp, _ := call(t, app, "GET", "/api/public/app-releases/tauri/tukifac/linux/x86_64/1.0.0", ""); resp.StatusCode != 204 {
		t.Errorf("otra plataforma debe ser 204, fue %d", resp.StatusCode)
	}
	if resp, _ := call(t, app, "GET", "/api/public/app-releases/tauri/tukichef/windows/x86_64/1.0.0", ""); resp.StatusCode != 204 {
		t.Errorf("otro producto sin versiones debe ser 204, fue %d", resp.StatusCode)
	}

	// latest: obligatoria solo avisa y se calcula respecto a la versión instalada.
	_, l := call(t, app, "GET", "/api/public/app-releases/latest?product=tukifac&platform=windows&current=2.5.0", "")
	if l["update_available"] != true || l["mandatory"] != true || l["version"] != "2.6.0" || l["sha256"] == "" || l["download_url"] == "" {
		t.Errorf("latest 2.5.0: %v", l)
	}
	if _, has := l["signature"]; has {
		t.Error("latest no debe exponer la firma")
	}
	_, l = call(t, app, "GET", "/api/public/app-releases/latest?product=tukifac&platform=windows&current=2.6.0", "")
	if l["update_available"] != false || l["mandatory"] != nil {
		t.Errorf("latest al día: %v", l)
	}
	if resp, _ := call(t, app, "GET", "/api/public/app-releases/latest?product=x", ""); resp.StatusCode != 400 {
		t.Errorf("parámetros faltantes: %d", resp.StatusCode)
	}

	// Descarga completa y con Range.
	want := exe(3000)
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/public/app-releases/%d/download", id2), nil)
	resp, _ = func() (*http.Response, error) { r, e := app.Test(req); return r, e }()
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !bytes.Equal(body, want) || resp.Header.Get("X-Content-SHA256") == "" {
		t.Fatalf("descarga: %d (%d bytes)", resp.StatusCode, len(body))
	}
	req = httptest.NewRequest("GET", fmt.Sprintf("/api/public/app-releases/%d/download", id2), nil)
	req.Header.Set("Range", "bytes=100-199")
	resp, _ = app.Test(req)
	part, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 206 || !bytes.Equal(part, want[100:200]) {
		t.Errorf("Range: %d, %d bytes", resp.StatusCode, len(part))
	}

	// Eliminar: la vigente no; la anterior sí (borra archivo y fila).
	if resp, out := call(t, app, "DELETE", fmt.Sprintf("/api/superadmin/app-releases/%d", id2), ""); resp.StatusCode != 409 {
		t.Errorf("borrar la vigente debe ser 409: %d %v", resp.StatusCode, out)
	}
	old := filepath.Join(service.ReleasesDir(), "tukifac", "2.5.0", "tukifac-tenant-2.5.0-x64-setup.exe")
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("falta el archivo de 2.5.0: %v", err)
	}
	if resp, out := call(t, app, "DELETE", fmt.Sprintf("/api/superadmin/app-releases/%d", id1), ""); resp.StatusCode != 200 {
		t.Fatalf("borrar anterior: %d %v", resp.StatusCode, out)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("el instalador anterior debía borrarse del disco")
	}
	// Retirar la vigente la saca del manifiesto.
	call(t, app, "POST", fmt.Sprintf("/api/superadmin/app-releases/%d/withdraw", id2), "")
	if resp, _ := call(t, app, "GET", "/api/public/app-releases/tauri/tukifac/windows/x86_64/1.0.0", ""); resp.StatusCode != 204 {
		t.Errorf("retirada debe dejar de ofrecerse: %d", resp.StatusCode)
	}
	if resp, out := call(t, app, "DELETE", fmt.Sprintf("/api/superadmin/app-releases/%d", id2), ""); resp.StatusCode != 200 {
		t.Errorf("borrar retirada (ya servida): %d %v", resp.StatusCode, out)
	}
	if _, err := service.New(database.CentralDB).Get(id2); err != service.ErrNotFound {
		t.Errorf("la fila de la versión retirada debía eliminarse: %v", err)
	}
}

func TestAndroidRelease(t *testing.T) {
	app := setup(t)
	f := map[string]string{"product": "tukichef", "platform": "android", "version": "1.10.0"}
	if code, _ := upload(t, app, f, nil, ""); code != 400 {
		t.Errorf("android sin versionCode/store_url: %d", code)
	}
	f["version_code"], f["store_url"] = "110000", "https://play.google.com/store/apps/details?id=com.tukifac.tukichef"
	f["mandatory"] = "true"
	code, out := upload(t, app, f, nil, "")
	if code != 201 {
		t.Fatalf("android: %d %v", code, out)
	}
	id := uint(out["data"].(map[string]any)["id"].(float64))
	call(t, app, "POST", fmt.Sprintf("/api/superadmin/app-releases/%d/publish", id), "")
	_, l := call(t, app, "GET", "/api/public/app-releases/latest?product=tukichef&platform=android&current=1.9.0", "")
	if l["update_available"] != true || l["store_url"] == "" || l["mandatory"] != true {
		t.Errorf("latest android: %v", l)
	}
	if _, has := l["download_url"]; has {
		t.Error("android no debe tener descarga")
	}
	// Por versionCode (lo que usa Play Store): mismo versionName pero build más viejo → hay actualización.
	_, l = call(t, app, "GET", "/api/public/app-releases/latest?product=tukichef&platform=android&current=1.10.0&current_code=109000", "")
	if l["update_available"] != true || l["store_url"] == "" || l["notes"] == nil {
		t.Errorf("latest android por versionCode (build viejo): %v", l)
	}
	_, l = call(t, app, "GET", "/api/public/app-releases/latest?product=tukichef&platform=android&current=1.9.0&current_code=110000", "")
	if l["update_available"] != false {
		t.Errorf("mismo versionCode no es actualización aunque el versionName sea menor: %v", l)
	}
	_, l = call(t, app, "GET", "/api/public/app-releases/latest?product=tukichef&platform=android&current=1.9.0&current_code=120000", "")
	if l["update_available"] != false {
		t.Errorf("versionCode mayor al publicado: sin aviso: %v", l)
	}
	if resp, _ := call(t, app, "GET", fmt.Sprintf("/api/public/app-releases/%d/download", id), ""); resp.StatusCode != 404 {
		t.Errorf("android sin descarga: %d", resp.StatusCode)
	}
}

func TestPermissionsPerRoute(t *testing.T) {
	app := setup(t)
	id := newWin(t, app, "2.5.0", nil)
	do := func(method, path, perms string) int {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("X-Test-Perms", perms)
		resp, _ := app.Test(req)
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	p := fmt.Sprintf("/api/superadmin/app-releases/%d", id)
	if c := do("GET", "/api/superadmin/app-releases", "app_releases.view"); c != 200 {
		t.Errorf("view puede listar: %d", c)
	}
	if c := do("GET", "/api/superadmin/app-releases", "equipos.view"); c != 403 {
		t.Errorf("sin permiso no lista: %d", c)
	}
	if c := do("POST", p+"/publish", "app_releases.view"); c != 403 {
		t.Errorf("view no publica: %d", c)
	}
	if c := do("DELETE", p, "app_releases.manage"); c != 403 {
		t.Errorf("manage no elimina: %d", c)
	}
	if c := do("GET", p+"/download", "app_releases.view"); c != 200 {
		t.Errorf("view descarga borrador para revisar: %d", c)
	}
}

func TestRangeVariantsAndNoLeakedHandle(t *testing.T) {
	app := setup(t)
	id := newWin(t, app, "2.5.0", nil)
	call(t, app, "POST", fmt.Sprintf("/api/superadmin/app-releases/%d/publish", id), "")
	want := exe(3000)
	get := func(rng string) (int, []byte, string) {
		req := httptest.NewRequest("GET", fmt.Sprintf("/api/public/app-releases/%d/download", id), nil)
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, b, resp.Header.Get("Content-Range")
	}
	if c, b, cr := get("bytes=0-0"); c != 206 || len(b) != 1 || cr != "bytes 0-0/3000" {
		t.Errorf("0-0: %d %d %s", c, len(b), cr)
	}
	if c, b, _ := get("bytes=2900-"); c != 206 || !bytes.Equal(b, want[2900:]) {
		t.Errorf("a-: %d %d", c, len(b))
	}
	if c, b, _ := get("bytes=-50"); c != 206 || !bytes.Equal(b, want[2950:]) {
		t.Errorf("-n: %d %d", c, len(b))
	}
	if c, b, _ := get("bytes=100-99999"); c != 206 || !bytes.Equal(b, want[100:]) {
		t.Errorf("fin excedido: %d %d", c, len(b))
	}
	if c, _, cr := get("bytes=5000-"); c != 416 || cr != "bytes */3000" {
		t.Errorf("fuera de rango: %d %s", c, cr)
	}
	// El archivo no debe quedar abierto tras servirlo: si lo estuviera, en Windows no se podría renombrar
	// (y en Linux el espacio del archivo borrado no se liberaría).
	f := filepath.Join(service.ReleasesDir(), "tukifac", "2.5.0", "tukifac-tenant-2.5.0-x64-setup.exe")
	if err := os.Rename(f, f+".x"); err != nil {
		t.Errorf("el instalador quedó abierto después de servirlo: %v", err)
	}
}
