package restaurantperm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"tukifac/pkg/tenantcache"
)

const cacheTTL = 15 * time.Minute

// PermissionSchemaVersion incrementar al cambiar plantillas EmployeeTypeToKeys / LegacyRoleToKeys.
const PermissionSchemaVersion uint = 5

type memEntry struct {
	keys    []string
	expires time.Time
}

var (
	memMu sync.RWMutex
	mem   = map[string]memEntry{}
)

// cacheKey namespaced por slug (evita colisión tenantID=0 o IDs reutilizados entre tenants).
func cacheKey(tenantSlug string, tenantID, userID, version uint) string {
	slug := strings.TrimSpace(tenantSlug)
	if slug == "" {
		slug = fmt.Sprintf("id%d", tenantID)
	}
	return fmt.Sprintf("%stenant:%s:rp:%d:%d:v%d:ps%d", tenantcache.TenantKeyPrefix, slug, tenantID, userID, version, PermissionSchemaVersion)
}

func memKey(tenantSlug string, tenantID, userID, version uint) string {
	return cacheKey(tenantSlug, tenantID, userID, version)
}

// GetCached devuelve permisos cacheados (Redis primero, memoria local).
func GetCached(tenantSlug string, tenantID, userID, version uint) ([]string, bool) {
	key := cacheKey(tenantSlug, tenantID, userID, version)
	if rdb := tenantcache.RDB(); rdb != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		raw, err := rdb.Get(ctx, key).Bytes()
		if err == nil && len(raw) > 0 {
			var keys []string
			if json.Unmarshal(raw, &keys) == nil {
				return keys, true
			}
		}
	}
	memMu.RLock()
	e, ok := mem[memKey(tenantSlug, tenantID, userID, version)]
	memMu.RUnlock()
	if ok && time.Now().Before(e.expires) {
		return e.keys, true
	}
	return nil, false
}

// SetCached guarda permisos en Redis y memoria.
func SetCached(tenantSlug string, tenantID, userID, version uint, keys []string) {
	key := cacheKey(tenantSlug, tenantID, userID, version)
	if rdb := tenantcache.RDB(); rdb != nil {
		raw, _ := json.Marshal(keys)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = rdb.Set(ctx, key, raw, cacheTTL).Err()
	}
	memMu.Lock()
	mem[memKey(tenantSlug, tenantID, userID, version)] = memEntry{keys: keys, expires: time.Now().Add(cacheTTL)}
	memMu.Unlock()
}

// InvalidateUser borra entradas conocidas de versión (best-effort).
func InvalidateUser(tenantSlug string, tenantID, userID, version uint) {
	key := cacheKey(tenantSlug, tenantID, userID, version)
	if rdb := tenantcache.RDB(); rdb != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = rdb.Del(ctx, key).Err()
	}
	memMu.Lock()
	delete(mem, memKey(tenantSlug, tenantID, userID, version))
	memMu.Unlock()
}

// InvalidateTenantMem limpia entradas en memoria del proceso para un slug (best-effort).
func InvalidateTenantMem(tenantSlug string) {
	tenantSlug = strings.TrimSpace(tenantSlug)
	if tenantSlug == "" {
		return
	}
	prefix := fmt.Sprintf("%stenant:%s:rp:", tenantcache.TenantKeyPrefix, tenantSlug)
	memMu.Lock()
	for k := range mem {
		if strings.HasPrefix(k, prefix) {
			delete(mem, k)
		}
	}
	memMu.Unlock()
}

// versionTTL cuánto se confía en la última versión leída de la BD antes de volver a consultarla. Es el retraso máximo
// con el que un cambio de rol llega a quien ya tiene sesión abierta (antes: hasta cacheTTL, 15 min).
const versionTTL = 3 * time.Second

type verEntry struct {
	ver     uint
	fetched time.Time
}

var (
	verMu sync.Mutex
	vers  = map[string]verEntry{}
)

// EffectiveVersion devuelve la versión de permisos vigente: la mayor entre la del token y la que hay hoy en la BD
// (perm_cache_version, que sube al editar, restaurar o asignar un rol). El token se emite al entrar y trae la versión de
// ese momento: usarla sola dejaba la caché «vieja» hasta que expiraba. `fetch` lee la versión actual de la BD y solo se
// llama una vez cada versionTTL por empresa y proceso. Si falla, se usa la del token (comportamiento anterior).
func EffectiveVersion(tenantSlug string, tenantID, tokenVer uint, fetch func() (uint, error)) uint {
	slug := strings.TrimSpace(tenantSlug)
	if slug == "" {
		slug = fmt.Sprintf("id%d", tenantID)
	}
	now := time.Now()
	verMu.Lock()
	e, ok := vers[slug]
	verMu.Unlock()
	if !ok || now.Sub(e.fetched) >= versionTTL {
		v, err := fetch()
		if err != nil {
			if tokenVer > e.ver {
				return tokenVer
			}
			return e.ver
		}
		e = verEntry{ver: v, fetched: now}
		verMu.Lock()
		vers[slug] = e
		verMu.Unlock()
	}
	if tokenVer > e.ver {
		return tokenVer
	}
	return e.ver
}

// ForgetVersion olvida la versión leída de una empresa (la siguiente petición vuelve a consultar la BD).
func ForgetVersion(tenantSlug string) {
	verMu.Lock()
	delete(vers, strings.TrimSpace(tenantSlug))
	verMu.Unlock()
}
