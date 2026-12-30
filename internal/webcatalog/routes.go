// Package webcatalog rutas del catálogo web de la empresa: administración en el panel central
// (/api/superadmin/web-catalog) y vitrina pública de solo lectura (/api/public/web-catalog).
package webcatalog

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"tukifac/pkg/saas"

	"tukifac/internal/webcatalog/service"
	"tukifac/pkg/database"
	"tukifac/pkg/imageprocess"
	"tukifac/pkg/middleware"
	"tukifac/pkg/storagepaths"

	"github.com/gofiber/fiber/v3"
)

const (
	imageDir      = "web-catalog"
	imageURLBase  = service.ImageURLBase
	maxImageBytes = 8 << 20
	maxPixels     = 40_000_000
)

func svc() *service.Service { return service.New(database.CentralDB) }

// RegisterPublicRoutes vitrina sin sesión ni tenant; va antes de TenantResolver.
func RegisterPublicRoutes(app *fiber.App) {
	app.Get("/api/public/web-catalog", func(c fiber.Ctx) error {
		data, err := svc().Public()
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "No se pudo cargar el catálogo"})
		}
		c.Set("Cache-Control", "public, max-age=60")
		return c.JSON(data)
	})
}

// RegisterRoutes monta /api/superadmin/web-catalog/*. saAPI ya viene con SuperAdminAuthAPI().
func RegisterRoutes(saAPI fiber.Router) {
	view := middleware.RequireSAPermission("catalogo_web.view")
	manage := middleware.RequireSAPermission("catalogo_web.manage")

	saAPI.Get("/web-catalog", view, list)
	saAPI.Put("/web-catalog/settings", manage, saveSettings)
	saAPI.Post("/web-catalog/image", manage, uploadStoreImage)
	saAPI.Post("/web-catalog/categories", manage, saveCategory)
	saAPI.Put("/web-catalog/categories/:id", manage, saveCategory)
	saAPI.Delete("/web-catalog/categories/:id", manage, deleteCategory)
	saAPI.Put("/web-catalog/items/:kind/:id", manage, saveItem)
	saAPI.Post("/web-catalog/items/:kind/:id/image", manage, uploadImage)
}

func fail(c fiber.Ctx, err error) error {
	if errors.Is(err, service.ErrValidation) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": service.Message(err)})
	}
	return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Error interno: " + err.Error()})
}

func badRequest(c fiber.Ctx, msg string) error {
	return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
}

func paramID(c fiber.Ctx) uint {
	n, _ := strconv.ParseUint(c.Params("id"), 10, 32)
	return uint(n)
}

func audit(c fiber.Ctx, action string, entityID uint, payload any) {
	b, _ := json.Marshal(payload)
	userID, _ := c.Locals("sa_user_id").(uint)
	database.WriteAuditLog(&database.AuditLog{
		UserID: userID, Action: action, Entity: "web_catalog", EntityID: entityID, Payload: string(b), IPAddress: c.IP(),
	})
}

func list(c fiber.Ctx) error {
	s := svc()
	rows, err := s.List()
	if err != nil {
		return fail(c, err)
	}
	cats, err := s.Categories()
	if err != nil {
		return fail(c, err)
	}
	settings, err := s.Store()
	if err != nil {
		return fail(c, err)
	}
	plans, err := saas.ListActivePlansView()
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(fiber.Map{"items": rows, "categories": cats, "settings": settings, "plans": plans})
}

func saveSettings(c fiber.Ctx) error {
	var in service.StoreConfig
	if err := c.Bind().JSON(&in); err != nil {
		return badRequest(c, "Datos inválidos")
	}
	st, removed, err := svc().SaveStore(in)
	if err != nil {
		return fail(c, err)
	}
	for _, u := range removed {
		removeImage(u)
	}
	audit(c, "web_catalog_settings_updated", 1, st)
	return c.JSON(fiber.Map{"data": st})
}

func saveCategory(c fiber.Ctx) error {
	var in struct {
		Name     string  `json:"name"`
		Sort     int     `json:"sort"`
		ImageURL *string `json:"image_url"`
	}
	if err := c.Bind().JSON(&in); err != nil {
		return badRequest(c, "Datos inválidos")
	}
	cat, err := svc().SaveCategory(paramID(c), in.Name, in.Sort, in.ImageURL)
	if err != nil {
		return fail(c, err)
	}
	audit(c, "web_catalog_category_saved", cat.ID, in)
	return c.JSON(fiber.Map{"data": cat})
}

func deleteCategory(c fiber.Ctx) error {
	id := paramID(c)
	if id == 0 {
		return badRequest(c, "ID inválido")
	}
	if err := svc().DeleteCategory(id); err != nil {
		return fail(c, err)
	}
	audit(c, "web_catalog_category_deleted", id, nil)
	return c.JSON(fiber.Map{"ok": true})
}

func saveItem(c fiber.Ctx) error {
	var in service.ItemInput
	if err := c.Bind().JSON(&in); err != nil {
		return badRequest(c, "Datos inválidos")
	}
	it, removed, err := svc().Save(c.Params("kind"), paramID(c), in)
	if err != nil {
		return fail(c, err)
	}
	for _, u := range removed {
		removeImage(u)
	}
	audit(c, "web_catalog_item_saved", it.ID, in)
	return c.JSON(fiber.Map{"data": it})
}

// storeImage valida, optimiza y guarda la imagen del formulario. msg != "" es error del usuario.
func storeImage(c fiber.Ctx) (url, msg string, err error) {
	fh, ferr := c.FormFile("image")
	if ferr != nil {
		return "", "Falta la imagen", nil
	}
	if fh.Size > maxImageBytes {
		return "", "La imagen supera los 8 MB", nil
	}
	f, err := fh.Open()
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxImageBytes))
	if err != nil {
		return "", "", err
	}
	ext, ok := imageExt(data)
	if !ok {
		return "", "Usa una imagen JPG, PNG o WEBP", nil
	}
	if res, optimized := imageprocess.Optimize(data, ext); optimized {
		data, ext = res.Data, res.Extension
	}
	name := make([]byte, 12)
	if _, err := rand.Read(name); err != nil {
		return "", "", err
	}
	file := hex.EncodeToString(name) + "." + strings.TrimPrefix(ext, ".")
	dir := storagepaths.FilePath(imageDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(filepath.Join(dir, file), data, 0o644); err != nil {
		return "", "", err
	}
	return imageURLBase + file, "", nil
}

// uploadStoreImage sube logo, fondo, banner o imagen de categoría; queda aplicada al guardar.
func uploadStoreImage(c fiber.Ctx) error {
	url, msg, err := storeImage(c)
	if err != nil {
		return fail(c, err)
	}
	if msg != "" {
		return badRequest(c, msg)
	}
	audit(c, "web_catalog_image_uploaded", 0, url)
	return c.JSON(fiber.Map{"url": url})
}

func uploadImage(c fiber.Ctx) error {
	url, msg, err := storeImage(c)
	if err != nil {
		return fail(c, err)
	}
	if msg != "" {
		return badRequest(c, msg)
	}
	it, err := svc().AddImage(c.Params("kind"), paramID(c), url)
	if err != nil {
		removeImage(url)
		return fail(c, err)
	}
	audit(c, "web_catalog_image_added", it.ID, url)
	return c.JSON(fiber.Map{"data": it})
}

// imageExt valida por contenido (no por el nombre que envía el navegador).
func imageExt(data []byte) (string, bool) {
	if len(data) > 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return ".webp", true
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width*cfg.Height > maxPixels {
		return "", false
	}
	switch format {
	case "jpeg":
		return ".jpg", true
	case "png":
		return ".png", true
	}
	return "", false
}

func removeImage(url string) {
	name, ok := strings.CutPrefix(url, imageURLBase)
	if !ok || name == "" || name != filepath.Base(name) {
		return
	}
	_ = os.Remove(filepath.Join(storagepaths.FilePath(imageDir), name))
}
