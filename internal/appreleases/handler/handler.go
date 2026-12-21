// Package handler: API de versiones de las apps. Superadmin (subir/publicar/retirar/eliminar) y pública
// (última versión, manifiesto del updater de Tauri v2 y descarga del instalador).
package handler

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"

	"tukifac/config"
	"tukifac/internal/appreleases/service"
	"tukifac/pkg/database"

	"github.com/gofiber/fiber/v3"
)

type Handler struct{}

func New() *Handler { return &Handler{} }

func svc() *service.Service { return service.New(database.CentralDB) }

func fail(c fiber.Ctx, err error) error {
	if err == service.ErrNotFound {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	if v, ok := service.IsValidation(err); ok {
		code := fiber.StatusBadRequest
		if v.Conflict {
			code = fiber.StatusConflict
		}
		return c.Status(code).JSON(fiber.Map{"error": v.Msg})
	}
	return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Error interno: " + err.Error()})
}

func idParam(c fiber.Ctx) (uint, bool) {
	n, err := strconv.ParseUint(c.Params("id"), 10, 32)
	if err != nil || n == 0 {
		_ = c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ID inválido"})
		return 0, false
	}
	return uint(n), true
}

func audit(c fiber.Ctx, action string, id uint, payload any) {
	b, _ := json.Marshal(payload)
	uid, _ := c.Locals("sa_user_id").(uint)
	database.WriteAuditLog(&database.AuditLog{
		UserID: uid, Action: action, Entity: "app_release", EntityID: id, Payload: string(b), IPAddress: c.IP(),
	})
}

// ── Superadmin ────────────────────────────────────────────────────────────

func (h *Handler) List(c fiber.Ctx) error {
	rows, err := svc().List(c.Query("product"), c.Query("platform"))
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(fiber.Map{"data": rows, "max_installer_mb": service.MaxInstallerBytes >> 20})
}

func (h *Handler) Create(c fiber.Ctx) error {
	in := service.CreateInput{
		Product:       c.FormValue("product"),
		Platform:      c.FormValue("platform"),
		Version:       c.FormValue("version"),
		Notes:         c.FormValue("notes"),
		StoreURL:      c.FormValue("store_url"),
		Mandatory:     c.FormValue("mandatory") == "true" || c.FormValue("mandatory") == "1",
		SignatureText: c.FormValue("signature_text"),
	}
	in.VersionCode, _ = strconv.Atoi(strings.TrimSpace(c.FormValue("version_code")))
	in.CreatedBy, _ = c.Locals("sa_user_id").(uint)

	if fh, err := c.FormFile("installer"); err == nil && fh != nil {
		f, err := fh.Open()
		if err != nil {
			return fail(c, err)
		}
		defer f.Close()
		in.Installer, in.InstallerName, in.InstallerSize = f, fh.Filename, fh.Size
	}
	if sf, err := c.FormFile("signature"); err == nil && sf != nil {
		if sf.Size > 8<<10 {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "el archivo de firma es demasiado grande: debe ser el .sig"})
		}
		f, err := sf.Open()
		if err != nil {
			return fail(c, err)
		}
		defer f.Close()
		b, _ := io.ReadAll(io.LimitReader(f, 8<<10))
		in.SignatureText = string(b)
	}

	r, err := svc().Create(in)
	if err != nil {
		return fail(c, err)
	}
	audit(c, "app_release_created", r.ID, fiber.Map{"product": r.Product, "platform": r.Platform, "version": r.Version, "size": r.FileSize, "sha256": r.SHA256})
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"data": r})
}

func (h *Handler) Update(c fiber.Ctx) error {
	id, ok := idParam(c)
	if !ok {
		return nil
	}
	var body struct {
		Notes       *string `json:"notes"`
		Mandatory   *bool   `json:"mandatory"`
		StoreURL    *string `json:"store_url"`
		VersionCode *int    `json:"version_code"`
	}
	if err := c.Bind().JSON(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Datos inválidos"})
	}
	r, err := svc().Update(id, service.UpdateInput{Notes: body.Notes, Mandatory: body.Mandatory, StoreURL: body.StoreURL, VersionCode: body.VersionCode})
	if err != nil {
		return fail(c, err)
	}
	audit(c, "app_release_updated", id, body)
	return c.JSON(fiber.Map{"data": r})
}

func (h *Handler) Publish(c fiber.Ctx) error {
	id, ok := idParam(c)
	if !ok {
		return nil
	}
	r, err := svc().Publish(id)
	if err != nil {
		return fail(c, err)
	}
	audit(c, "app_release_published", id, fiber.Map{"version": r.Version, "mandatory": r.Mandatory})
	return c.JSON(fiber.Map{"data": r})
}

func (h *Handler) Withdraw(c fiber.Ctx) error {
	id, ok := idParam(c)
	if !ok {
		return nil
	}
	r, err := svc().Withdraw(id)
	if err != nil {
		return fail(c, err)
	}
	audit(c, "app_release_withdrawn", id, fiber.Map{"version": r.Version})
	return c.JSON(fiber.Map{"data": r})
}

func (h *Handler) Delete(c fiber.Ctx) error {
	id, ok := idParam(c)
	if !ok {
		return nil
	}
	r, err := svc().Get(id)
	if err != nil {
		return fail(c, err)
	}
	if err := svc().Delete(id); err != nil {
		return fail(c, err)
	}
	audit(c, "app_release_deleted", id, fiber.Map{"product": r.Product, "platform": r.Platform, "version": r.Version, "file": r.FilePath})
	return c.JSON(fiber.Map{"message": "Versión eliminada"})
}

// AdminDownload permite al superadmin bajar cualquier versión (también borradores) para revisarla.
func (h *Handler) AdminDownload(c fiber.Ctx) error {
	id, ok := idParam(c)
	if !ok {
		return nil
	}
	r, err := svc().Get(id)
	if err != nil {
		return fail(c, err)
	}
	return sendInstaller(c, r)
}

// ── Público ───────────────────────────────────────────────────────────────

func publicBase(c fiber.Ctx) string {
	if u := strings.TrimRight(strings.TrimSpace(config.AppConfig.APIPublicURL), "/"); u != "" {
		return u
	}
	return c.BaseURL()
}

func downloadURL(c fiber.Ctx, r *database.AppRelease) string {
	return publicBase(c) + "/api/public/app-releases/" + strconv.FormatUint(uint64(r.ID), 10) + "/download"
}

// closingSection lee un tramo del archivo y lo cierra al terminar la respuesta. fasthttp cierra el body stream
// (io.Closer) cuando acaba de enviarlo, así el archivo no queda abierto: SendFile/ServeFile mantiene el descriptor
// en una caché, y en Linux un archivo borrado con el descriptor abierto sigue ocupando disco (no se «libera espacio»).
type closingSection struct {
	*io.SectionReader
	f *os.File
}

func (c closingSection) Close() error { return c.f.Close() }

// parseRange interpreta «bytes=a-b», «bytes=a-» o «bytes=-n» (un solo tramo). ok=false si no es válido/satisfacible.
func parseRange(h string, size int64) (start, end int64, ok bool) {
	h = strings.TrimSpace(h)
	if !strings.HasPrefix(h, "bytes=") || strings.Contains(h, ",") || size <= 0 {
		return 0, 0, false
	}
	a, b, found := strings.Cut(strings.TrimPrefix(h, "bytes="), "-")
	if !found {
		return 0, 0, false
	}
	if a == "" { // últimos n bytes
		n, err := strconv.ParseInt(b, 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, false
		}
		if n > size {
			n = size
		}
		return size - n, size - 1, true
	}
	start, err := strconv.ParseInt(a, 10, 64)
	if err != nil || start < 0 || start >= size {
		return 0, 0, false
	}
	end = size - 1
	if b != "" {
		e, err := strconv.ParseInt(b, 10, 64)
		if err != nil || e < start {
			return 0, 0, false
		}
		if e < end {
			end = e
		}
	}
	return start, end, true
}

func sendInstaller(c fiber.Ctx, r *database.AppRelease) error {
	if r.FilePath == "" {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "esta versión no tiene instalador"})
	}
	f, err := os.Open(service.FullPath(r))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "instalador no disponible"})
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "no se pudo leer el instalador"})
	}
	size := st.Size()
	c.Set("Content-Disposition", `attachment; filename="`+r.FileName+`"`)
	c.Set("X-Content-SHA256", r.SHA256)
	c.Set("Content-Type", "application/octet-stream")
	c.Set("Accept-Ranges", "bytes")

	start, length := int64(0), size
	status := fiber.StatusOK
	if rh := c.Get("Range"); rh != "" {
		s, e, ok := parseRange(rh, size)
		if !ok {
			_ = f.Close()
			c.Set("Content-Range", "bytes */"+strconv.FormatInt(size, 10))
			return c.SendStatus(fiber.StatusRequestedRangeNotSatisfiable)
		}
		start, length, status = s, e-s+1, fiber.StatusPartialContent
		c.Set("Content-Range", "bytes "+strconv.FormatInt(s, 10)+"-"+strconv.FormatInt(e, 10)+"/"+strconv.FormatInt(size, 10))
	}
	c.Status(status)
	return c.SendStream(closingSection{io.NewSectionReader(f, start, length), f}, int(length))
}

// PublicLatest GET /api/public/app-releases/latest?product=&platform=&current=[&current_code=] (current_code solo Android)
// Sin sesión: la app lo consulta al abrir, antes del login.
func (h *Handler) PublicLatest(c fiber.Ctx) error {
	product, platform := strings.ToLower(c.Query("product")), strings.ToLower(c.Query("platform"))
	current := strings.TrimSpace(c.Query("current"))
	if product == "" || (platform != "windows" && platform != "android") {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "indica product y platform (windows|android)"})
	}
	s := svc()
	latest, err := s.Latest(product, platform)
	if err != nil {
		return fail(c, err)
	}
	c.Set("Cache-Control", "no-store")
	if latest == nil {
		return c.JSON(fiber.Map{"update_available": false})
	}
	cur := current
	if cur == "" {
		cur = "0.0.0"
	}
	available := service.CompareVersions(latest.Version, cur) > 0
	// Android: la app manda además el versionCode instalado (current_code) y manda ese número, que es el que usa
	// Play Store para decidir si una versión es más nueva (cubre también un build nuevo con el mismo versionName).
	code, _ := strconv.Atoi(strings.TrimSpace(c.Query("current_code")))
	byCode := platform == "android" && code > 0
	if byCode {
		available = latest.VersionCode > code
	}
	out := fiber.Map{
		"update_available": available,
		"version":          latest.Version,
		"version_code":     latest.VersionCode,
		"pub_date":         latest.PublishedAt,
	}
	if !available {
		return c.JSON(out)
	}
	mandatory, _ := s.MandatoryAbove(product, platform, cur)
	notes, _ := s.NotesBetween(product, platform, cur)
	if byCode {
		mandatory = mandatory || latest.Mandatory
		if notes == "" {
			notes = latest.Notes
		}
	}
	out["mandatory"] = mandatory // solo avisa: la app deja continuar
	out["notes"] = notes
	if platform == "windows" {
		out["download_url"] = downloadURL(c, latest)
		out["sha256"] = latest.SHA256
		out["size"] = latest.FileSize
	} else {
		out["store_url"] = latest.StoreURL
	}
	return c.JSON(out)
}

// PublicTauriManifest GET /api/public/app-releases/tauri/:product/:target/:arch/:current
// Formato dinámico del updater de Tauri v2: 204 si no hay nada nuevo; 200 con version/url/signature/notes/pub_date.
func (h *Handler) PublicTauriManifest(c fiber.Ctx) error {
	product, target, arch := strings.ToLower(c.Params("product")), strings.ToLower(c.Params("target")), strings.ToLower(c.Params("arch"))
	current := strings.TrimSpace(c.Params("current"))
	c.Set("Cache-Control", "no-store")
	if target != "windows" || arch != "x86_64" {
		return c.SendStatus(fiber.StatusNoContent)
	}
	s := svc()
	latest, err := s.Latest(product, "windows")
	if err != nil {
		return fail(c, err)
	}
	if latest == nil || latest.UpdaterSignature == "" || service.CompareVersions(latest.Version, current) <= 0 {
		return c.SendStatus(fiber.StatusNoContent)
	}
	notes, _ := s.NotesBetween(product, "windows", current)
	if notes == "" {
		notes = latest.Notes
	}
	pub := ""
	if latest.PublishedAt != nil {
		pub = latest.PublishedAt.UTC().Format("2006-01-02T15:04:05Z07:00")
	}
	return c.JSON(fiber.Map{
		"version":   latest.Version,
		"notes":     notes,
		"pub_date":  pub,
		"url":       downloadURL(c, latest),
		"signature": latest.UpdaterSignature,
	})
}

// PublicDownload GET /api/public/app-releases/:id/download — solo versiones publicadas. Soporta Range.
func (h *Handler) PublicDownload(c fiber.Ctx) error {
	id, ok := idParam(c)
	if !ok {
		return nil
	}
	r, err := svc().Get(id)
	if err != nil || r.Status != database.AppReleasePublished || r.Platform != "windows" {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "versión no disponible"})
	}
	return sendInstaller(c, r)
}
