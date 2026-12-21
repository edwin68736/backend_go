// Package service: versiones de las apps (Tukifac / Tukichef) que la central ofrece a los clientes.
package service

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"tukifac/pkg/database"
	"tukifac/pkg/storagepaths"

	"gorm.io/gorm"
)

// MaxInstallerBytes tope del instalador (el de Tukifac pesa ~5 MB; margen para crecer).
const MaxInstallerBytes = 80 << 20

// maxSignatureBytes la firma .sig de Tauri es texto corto (< 1 KB).
const maxSignatureBytes = 8 << 10

var (
	semverRe  = regexp.MustCompile(`^\d{1,4}\.\d{1,4}\.\d{1,4}$`)
	products  = map[string]string{"tukifac": "tukifac-tenant", "tukichef": "tukichef"}
	platforms = map[string]bool{"windows": true, "android": true}
)

// ValidationError error de datos del usuario (se responde 400/409, no 500).
type ValidationError struct {
	Msg      string
	Conflict bool
}

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }
func conflict(format string, a ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, a...), Conflict: true}
}

// IsValidation devuelve el ValidationError si lo es.
func IsValidation(err error) (*ValidationError, bool) {
	var v *ValidationError
	if errors.As(err, &v) {
		return v, true
	}
	return nil, false
}

// ErrNotFound la versión no existe.
var ErrNotFound = errors.New("versión no encontrada")

type Service struct{ db *gorm.DB }

func New(db *gorm.DB) *Service { return &Service{db: db} }

// ReleasesDir carpeta de instaladores. Vive bajo el volumen de storage (persiste en Docker) pero el handler
// público de /storage/* NO la sirve (ver routes.go): solo se descarga por /api/public/app-releases/:id/download.
func ReleasesDir() string {
	if d := strings.TrimSpace(os.Getenv("APP_RELEASES_DIR")); d != "" {
		return d
	}
	return storagepaths.FilePath("releases")
}

// ── semver ────────────────────────────────────────────────────────────────

func parseSemver(v string) [3]int {
	var out [3]int
	parts := strings.SplitN(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".", 3)
	for i := 0; i < 3 && i < len(parts); i++ {
		digits := parts[i]
		for j, r := range digits {
			if r < '0' || r > '9' {
				digits = digits[:j]
				break
			}
		}
		out[i], _ = strconv.Atoi(digits)
	}
	return out
}

// CompareVersions -1 si a<b, 0 si iguales, 1 si a>b.
func CompareVersions(a, b string) int {
	x, y := parseSemver(a), parseSemver(b)
	for i := 0; i < 3; i++ {
		if x[i] < y[i] {
			return -1
		}
		if x[i] > y[i] {
			return 1
		}
	}
	return 0
}

// ── alta ──────────────────────────────────────────────────────────────────

// CreateInput datos de una versión nueva. Installer/Signature solo para windows.
type CreateInput struct {
	Product     string
	Platform    string
	Version     string
	VersionCode int
	Notes       string
	Mandatory   bool
	StoreURL    string
	CreatedBy   uint

	InstallerName string
	Installer     io.Reader
	InstallerSize int64
	SignatureText string
}

// NormalizeSignature valida el contenido de un .sig de Tauri: texto base64 cuyo contenido decodificado empieza
// con "untrusted comment:" (formato minisign). Devuelve el texto limpio.
func NormalizeSignature(raw string) (string, error) {
	sig := strings.TrimSpace(raw)
	if sig == "" {
		return "", invalid("falta la firma (.sig) del instalador")
	}
	if len(sig) > maxSignatureBytes {
		return "", invalid("la firma es demasiado larga: ¿subiste el archivo .sig correcto?")
	}
	dec, err := base64.StdEncoding.DecodeString(sig)
	if err != nil || !strings.HasPrefix(string(dec), "untrusted comment:") {
		return "", invalid("la firma no tiene el formato del .sig de Tauri (debe ser el archivo generado junto al instalador)")
	}
	return sig, nil
}

func validateCommon(in *CreateInput) error {
	in.Product = strings.ToLower(strings.TrimSpace(in.Product))
	in.Platform = strings.ToLower(strings.TrimSpace(in.Platform))
	in.Version = strings.TrimPrefix(strings.TrimSpace(in.Version), "v")
	if _, ok := products[in.Product]; !ok {
		return invalid("producto inválido (tukifac o tukichef)")
	}
	if !platforms[in.Platform] {
		return invalid("plataforma inválida (windows o android)")
	}
	if !semverRe.MatchString(in.Version) {
		return invalid("la versión debe tener el formato x.y.z (ej. 2.6.0)")
	}
	in.Notes = strings.TrimSpace(in.Notes)
	if len(in.Notes) > 4000 {
		return invalid("las notas no pueden pasar de 4000 caracteres")
	}
	return nil
}

func validStoreURL(u string) bool {
	return strings.HasPrefix(u, "https://play.google.com/") || strings.HasPrefix(u, "market://")
}

// Create registra una versión en borrador. En windows guarda el instalador en disco (calcula SHA-256).
func (s *Service) Create(in CreateInput) (*database.AppRelease, error) {
	if err := validateCommon(&in); err != nil {
		return nil, err
	}
	rel := &database.AppRelease{
		Product: in.Product, Platform: in.Platform, Version: in.Version, Notes: in.Notes,
		Mandatory: in.Mandatory, Status: database.AppReleaseDraft, CreatedBy: in.CreatedBy,
	}

	var n int64
	if err := s.db.Model(&database.AppRelease{}).
		Where("product = ? AND platform = ? AND version = ?", in.Product, in.Platform, in.Version).Count(&n).Error; err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, conflict("ya existe la versión %s de %s para %s", in.Version, in.Product, in.Platform)
	}

	if in.Platform == "android" {
		rel.VersionCode = in.VersionCode
		rel.StoreURL = strings.TrimSpace(in.StoreURL)
		if rel.VersionCode < 1 {
			return nil, invalid("para Android indica el versionCode (número entero del build.gradle)")
		}
		if !validStoreURL(rel.StoreURL) {
			return nil, invalid("para Android indica el enlace de Play Store (https://play.google.com/...)")
		}
		return rel, s.db.Create(rel).Error
	}

	// windows
	if in.Installer == nil || in.InstallerSize <= 0 {
		return nil, invalid("falta el instalador (.exe)")
	}
	if in.InstallerSize > MaxInstallerBytes {
		return nil, invalid("el instalador no puede pesar más de %d MB", MaxInstallerBytes>>20)
	}
	ext := strings.ToLower(filepath.Ext(in.InstallerName))
	if ext != ".exe" && ext != ".msi" {
		return nil, invalid("el instalador debe ser un .exe (o .msi)")
	}
	sig, err := NormalizeSignature(in.SignatureText)
	if err != nil {
		return nil, err
	}

	name := fmt.Sprintf("%s-%s-x64-setup%s", products[in.Product], in.Version, ext)
	relPath := filepath.Join(in.Product, in.Version, name)
	full := filepath.Join(ReleasesDir(), relPath)
	size, sum, err := saveFile(full, in.Installer, ext)
	if err != nil {
		return nil, err
	}
	rel.FileName, rel.FilePath, rel.FileSize, rel.SHA256, rel.UpdaterSignature = name, filepath.ToSlash(relPath), size, sum, sig
	if err := s.db.Create(rel).Error; err != nil {
		_ = os.Remove(full)
		return nil, err
	}
	rel.HasSignature = true
	return rel, nil
}

// saveFile escribe a un temporal, valida la cabecera y renombra. Devuelve tamaño y SHA-256.
func saveFile(dst string, r io.Reader, ext string) (int64, string, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return 0, "", err
	}
	tmp := dst + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return 0, "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, MaxInstallerBytes+1))
	cerr := f.Close()
	if err == nil {
		err = cerr
	}
	if err == nil && n > MaxInstallerBytes {
		err = invalid("el instalador no puede pesar más de %d MB", MaxInstallerBytes>>20)
	}
	if err == nil && !hasInstallerMagic(tmp, ext) {
		err = invalid("el archivo no parece un instalador de Windows (%s)", ext)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return 0, "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return 0, "", err
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

func hasInstallerMagic(path, ext string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 8)
	if _, err := io.ReadFull(f, b); err != nil {
		return false
	}
	if ext == ".msi" {
		return b[0] == 0xD0 && b[1] == 0xCF && b[2] == 0x11 && b[3] == 0xE0 // OLE compound file
	}
	return b[0] == 'M' && b[1] == 'Z'
}

// ── edición / ciclo de vida ───────────────────────────────────────────────

func (s *Service) Get(id uint) (*database.AppRelease, error) {
	var r database.AppRelease
	if err := s.db.First(&r, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	r.HasSignature = r.UpdaterSignature != ""
	return &r, nil
}

// List historial (más reciente primero). product/platform opcionales.
func (s *Service) List(product, platform string) ([]database.AppRelease, error) {
	q := s.db.Model(&database.AppRelease{})
	if product != "" {
		q = q.Where("product = ?", strings.ToLower(product))
	}
	if platform != "" {
		q = q.Where("platform = ?", strings.ToLower(platform))
	}
	var rows []database.AppRelease
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if c := CompareVersions(rows[i].Version, rows[j].Version); c != 0 {
			return c > 0
		}
		return rows[i].ID > rows[j].ID
	})
	for i := range rows {
		rows[i].HasSignature = rows[i].UpdaterSignature != ""
	}
	return rows, nil
}

// UpdateInput campos editables.
type UpdateInput struct {
	Notes       *string
	Mandatory   *bool
	StoreURL    *string
	VersionCode *int
}

func (s *Service) Update(id uint, in UpdateInput) (*database.AppRelease, error) {
	r, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if in.Notes != nil {
		n := strings.TrimSpace(*in.Notes)
		if len(n) > 4000 {
			return nil, invalid("las notas no pueden pasar de 4000 caracteres")
		}
		r.Notes = n
	}
	if in.Mandatory != nil {
		r.Mandatory = *in.Mandatory
	}
	if r.Platform == "android" {
		if in.StoreURL != nil {
			u := strings.TrimSpace(*in.StoreURL)
			if !validStoreURL(u) {
				return nil, invalid("enlace de Play Store inválido")
			}
			r.StoreURL = u
		}
		if in.VersionCode != nil {
			if *in.VersionCode < 1 {
				return nil, invalid("versionCode inválido")
			}
			r.VersionCode = *in.VersionCode
		}
	}
	if err := s.db.Save(r).Error; err != nil {
		return nil, err
	}
	return r, nil
}

// Publish pasa a publicada. Verifica que el archivo exista en disco (windows).
func (s *Service) Publish(id uint) (*database.AppRelease, error) {
	r, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if r.Status == database.AppReleasePublished {
		return r, nil
	}
	if r.Platform == "windows" {
		if r.UpdaterSignature == "" || r.FilePath == "" {
			return nil, invalid("la versión no tiene instalador y firma")
		}
		if _, err := os.Stat(filepath.Join(ReleasesDir(), filepath.FromSlash(r.FilePath))); err != nil {
			return nil, invalid("el instalador ya no está en el disco del servidor: elimina esta versión y súbela de nuevo")
		}
	}
	now := time.Now()
	r.Status, r.PublishedAt = database.AppReleasePublished, &now
	if err := s.db.Save(r).Error; err != nil {
		return nil, err
	}
	return r, nil
}

// Withdraw deja de ofrecerla (el archivo se conserva hasta que se elimine).
func (s *Service) Withdraw(id uint) (*database.AppRelease, error) {
	r, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	r.Status = database.AppReleaseWithdrawn
	if err := s.db.Save(r).Error; err != nil {
		return nil, err
	}
	return r, nil
}

// Delete borra la fila y el instalador del disco. No deja borrar la versión publicada más reciente de su
// producto/plataforma (los clientes se quedarían sin nada que descargar): primero hay que retirarla.
func (s *Service) Delete(id uint) error {
	r, err := s.Get(id)
	if err != nil {
		return err
	}
	if r.Status == database.AppReleasePublished {
		if latest, _ := s.Latest(r.Product, r.Platform); latest != nil && latest.ID == r.ID {
			return conflict("esta es la versión publicada vigente: retírala primero (o publica una más nueva) antes de eliminarla")
		}
	}
	if err := s.db.Delete(&database.AppRelease{}, r.ID).Error; err != nil {
		return err
	}
	if r.FilePath != "" {
		full := filepath.Join(ReleasesDir(), filepath.FromSlash(r.FilePath))
		if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("la versión se eliminó pero no se pudo borrar el archivo %s: %w", r.FilePath, err)
		}
		_ = os.Remove(filepath.Dir(full)) // carpeta de la versión si quedó vacía
	}
	return nil
}

// FullPath ruta en disco del instalador.
func FullPath(r *database.AppRelease) string {
	return filepath.Join(ReleasesDir(), filepath.FromSlash(r.FilePath))
}

// ── consulta pública ──────────────────────────────────────────────────────

// Latest la versión publicada más alta de producto/plataforma; nil si no hay.
func (s *Service) Latest(product, platform string) (*database.AppRelease, error) {
	var rows []database.AppRelease
	if err := s.db.Where("product = ? AND platform = ? AND status = ?", strings.ToLower(product), strings.ToLower(platform), database.AppReleasePublished).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	var best *database.AppRelease
	for i := range rows {
		if best == nil || CompareVersions(rows[i].Version, best.Version) > 0 {
			best = &rows[i]
		}
	}
	return best, nil
}

// MandatoryAbove true si existe una versión publicada marcada obligatoria y mayor que current.
func (s *Service) MandatoryAbove(product, platform, current string) (bool, error) {
	var rows []database.AppRelease
	if err := s.db.Where("product = ? AND platform = ? AND status = ? AND mandatory = ?",
		strings.ToLower(product), strings.ToLower(platform), database.AppReleasePublished, true).Find(&rows).Error; err != nil {
		return false, err
	}
	for _, r := range rows {
		if CompareVersions(r.Version, current) > 0 {
			return true, nil
		}
	}
	return false, nil
}

// NotesBetween junta las notas de las versiones publicadas posteriores a current (más nueva primero).
func (s *Service) NotesBetween(product, platform, current string) (string, error) {
	rows, err := s.List(product, platform)
	if err != nil {
		return "", err
	}
	var parts []string
	for _, r := range rows {
		if r.Status == database.AppReleasePublished && CompareVersions(r.Version, current) > 0 && strings.TrimSpace(r.Notes) != "" {
			parts = append(parts, fmt.Sprintf("Versión %s\n%s", r.Version, r.Notes))
		}
	}
	return strings.Join(parts, "\n\n"), nil
}
