package staff

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"tukifac/pkg/database"
	"tukifac/pkg/restaurantperm"

	"gorm.io/gorm"
)

// RoleItem rol de Tukichef con sus claves cortas de permiso.
type RoleItem struct {
	ID          uint     `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	BaseType    string   `json:"base_type"`
	IsSystem    bool     `json:"is_system"`
	Permissions []string `json:"permissions"`
	StaffCount  int64    `json:"staff_count"`
	// Modified: rol de sistema con permisos distintos a los originales (se puede restaurar).
	Modified bool `json:"modified"`
}

var (
	ErrRoleNotFound  = errors.New("rol no encontrado")
	ErrRoleSystem    = errors.New("los roles del sistema no se pueden modificar")
	ErrRoleInUse     = errors.New("el rol está asignado a personal activo")
	ErrRoleBaseType  = errors.New("tipo base no válido (cashier, waiter, cook o driver)")
	ErrRoleNameEmpty = errors.New("el nombre del rol es requerido")
	ErrRoleKeepManage = errors.New("este rol debe conservar «Administrar el restaurante»: sin él nadie podría gestionar Tukichef")
	ErrRoleNotSystem = errors.New("solo los roles del sistema se pueden restaurar")
)

// systemRoleIDForType rol de sistema Tukichef cuyo tipo base es et (siembra el catálogo si falta).
func (s *Service) systemRoleIDForType(et string) (uint, bool, error) {
	name := ""
	for _, sr := range restaurantperm.SystemRoles {
		if sr.BaseType == et {
			name = sr.Name
		}
	}
	if name == "" {
		return 0, false, nil
	}
	var r database.TenantRole
	err := s.db.Where("name = ? AND product = ?", name, database.ProductTukichef).First(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if serr := SeedRestaurantRoles(s.db); serr != nil {
			return 0, false, serr
		}
		err = s.db.Where("name = ? AND product = ?", name, database.ProductTukichef).First(&r).Error
	}
	if err != nil {
		return 0, false, err
	}
	return r.ID, true, nil
}

// assignSystemRoleOfType fija en la fila de personal el rol de sistema de su tipo (no toca tipo ni flags).
func (s *Service) assignSystemRoleOfType(staffID uint, et string) error {
	id, ok, err := s.systemRoleIDForType(et)
	if err != nil || !ok {
		return err
	}
	return s.db.Model(&database.TenantRestaurantStaff{}).Where("id = ?", staffID).UpdateColumn("role_id", id).Error
}

// requiresManagePerm el rol de administrador de sistema no puede quedarse sin s.m.
func requiresManagePerm(r *database.TenantRole) bool {
	return r.IsSystem && (r.BaseType == "admin")
}

// roleKeys claves cortas de un rol Tukichef leídas de tenant_role_permissions.
func (s *Service) roleKeys(roleID uint) ([]string, error) {
	var perms []database.TenantPermission
	err := s.db.Table("tenant_permissions").
		Select("tenant_permissions.module, tenant_permissions.action").
		Joins("INNER JOIN tenant_role_permissions ON tenant_role_permissions.permission_id = tenant_permissions.id").
		Where("tenant_role_permissions.role_id = ? AND tenant_permissions.product = ?", roleID, database.ProductTukichef).
		Find(&perms).Error
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(perms))
	for _, p := range perms {
		if k := restaurantperm.KeyFor(p.Module, p.Action); k != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys, nil
}

// loadRestaurantRole devuelve el rol si existe y es de Tukichef.
func (s *Service) loadRestaurantRole(id uint) (*database.TenantRole, error) {
	var r database.TenantRole
	if err := s.db.Where("id = ? AND product = ?", id, database.ProductTukichef).First(&r).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrRoleNotFound
		}
		return nil, err
	}
	return &r, nil
}

// ListRoles roles Tukichef (siembra el catálogo si el tenant aún no lo tiene).
func (s *Service) ListRoles() ([]RoleItem, error) {
	var roles []database.TenantRole
	if err := s.db.Where("product = ? AND name <> ?", database.ProductTukichef, operativeRestaurantRoleName).
		Order("is_system DESC, name ASC").Find(&roles).Error; err != nil {
		return nil, err
	}
	if len(roles) == 0 {
		if err := SeedRestaurantRoles(s.db); err != nil {
			return nil, err
		}
		if err := s.db.Where("product = ? AND name <> ?", database.ProductTukichef, operativeRestaurantRoleName).
			Order("is_system DESC, name ASC").Find(&roles).Error; err != nil {
			return nil, err
		}
	}
	out := make([]RoleItem, 0, len(roles))
	for _, r := range roles {
		keys, err := s.roleKeys(r.ID)
		if err != nil {
			return nil, err
		}
		var n int64
		s.db.Model(&database.TenantRestaurantStaff{}).Where("role_id = ? AND is_active = ?", r.ID, true).Count(&n)
		modified := r.IsSystem && keySetID(keys) != keySetID(restaurantperm.SystemRoleKeys(r.BaseType))
		out = append(out, RoleItem{ID: r.ID, Name: r.Name, Description: r.Description, BaseType: r.BaseType,
			IsSystem: r.IsSystem, Permissions: keys, StaffCount: n, Modified: modified})
	}
	return out, nil
}

// permissionIDs resuelve claves cortas válidas a IDs del catálogo Tukichef.
func (s *Service) permissionIDs(keys []string) ([]uint, error) {
	if err := SeedRestaurantRoles(s.db); err != nil {
		return nil, err
	}
	var ids []uint
	seen := map[string]bool{}
	for _, k := range keys {
		if seen[k] {
			continue
		}
		seen[k] = true
		var e *restaurantperm.CatalogEntry
		for i := range restaurantperm.Catalog {
			if restaurantperm.Catalog[i].Key == k {
				e = &restaurantperm.Catalog[i]
			}
		}
		if e == nil {
			return nil, fmt.Errorf("permiso desconocido: %s", k)
		}
		var p database.TenantPermission
		if err := s.db.Where("module = ? AND action = ? AND product = ?", e.Module, e.Action, database.ProductTukichef).First(&p).Error; err != nil {
			return nil, err
		}
		ids = append(ids, p.ID)
	}
	return ids, nil
}

func validBaseType(bt string) bool {
	for _, t := range restaurantperm.CustomBaseTypes {
		if t == bt {
			return true
		}
	}
	return false
}

func (s *Service) setRoleKeys(tx *gorm.DB, roleID uint, keys []string) error {
	ids, err := (&Service{db: tx}).permissionIDs(keys)
	if err != nil {
		return err
	}
	if err := tx.Where("role_id = ?", roleID).Delete(&database.TenantRolePermission{}).Error; err != nil {
		return err
	}
	for _, id := range ids {
		if err := tx.Create(&database.TenantRolePermission{RoleID: roleID, PermissionID: id}).Error; err != nil {
			return err
		}
	}
	return nil
}

// CreateRole crea un rol Tukichef propio del tenant.
func (s *Service) CreateRole(name, description, baseType string, keys []string) (*RoleItem, error) {
	name = strings.TrimSpace(name)
	baseType = normalizeEmployeeType(baseType)
	if name == "" {
		return nil, ErrRoleNameEmpty
	}
	if !validBaseType(baseType) {
		return nil, ErrRoleBaseType
	}
	var dup int64
	s.db.Model(&database.TenantRole{}).Where("name = ? AND product = ?", name, database.ProductTukichef).Count(&dup)
	if dup > 0 {
		return nil, errors.New("ya existe un rol con ese nombre")
	}
	var id uint
	err := s.db.Transaction(func(tx *gorm.DB) error {
		r := database.TenantRole{Name: name, Description: strings.TrimSpace(description), Product: database.ProductTukichef, BaseType: baseType}
		if err := tx.Create(&r).Error; err != nil {
			return err
		}
		id = r.ID
		return s.setRoleKeys(tx, r.ID, keys)
	})
	if err != nil {
		return nil, err
	}
	return s.getRoleItem(id)
}

func (s *Service) getRoleItem(id uint) (*RoleItem, error) {
	items, err := s.ListRoles()
	if err != nil {
		return nil, err
	}
	for i := range items {
		if items[i].ID == id {
			return &items[i], nil
		}
	}
	return nil, ErrRoleNotFound
}

// UpdateRole edita un rol propio. Cambiarlo invalida la caché de permisos de todo el personal.
func (s *Service) UpdateRole(id uint, name, description, baseType string, keys []string) (*RoleItem, error) {
	r, err := s.loadRestaurantRole(id)
	if err != nil {
		return nil, err
	}
	if r.IsSystem {
		// Roles de sistema: solo cambian los permisos. Nombre, descripción y tipo base (estación de PIN) son fijos.
		if requiresManagePerm(r) {
			ok := false
			for _, k := range keys {
				ok = ok || k == restaurantperm.SettingsManage
			}
			if !ok {
				return nil, ErrRoleKeepManage
			}
		}
		if err := s.db.Transaction(func(tx *gorm.DB) error { return s.setRoleKeys(tx, id, keys) }); err != nil {
			return nil, err
		}
		_ = s.BumpPermCacheVersion()
		return s.getRoleItem(id)
	}
	name = strings.TrimSpace(name)
	baseType = normalizeEmployeeType(baseType)
	if name == "" {
		return nil, ErrRoleNameEmpty
	}
	if !validBaseType(baseType) {
		return nil, ErrRoleBaseType
	}
	var dup int64
	s.db.Model(&database.TenantRole{}).Where("name = ? AND product = ? AND id <> ?", name, database.ProductTukichef, id).Count(&dup)
	if dup > 0 {
		return nil, errors.New("ya existe un rol con ese nombre")
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&database.TenantRole{}).Where("id = ?", id).
			Updates(map[string]interface{}{"name": name, "description": strings.TrimSpace(description), "base_type": baseType}).Error; err != nil {
			return err
		}
		if err := s.setRoleKeys(tx, id, keys); err != nil {
			return err
		}
		// El personal con este rol hereda el nuevo tipo base (estación de PIN).
		return tx.Model(&database.TenantRestaurantStaff{}).Where("role_id = ?", id).Update("employee_type", baseType).Error
	})
	if err != nil {
		return nil, err
	}
	_ = s.BumpPermCacheVersion()
	return s.getRoleItem(id)
}

// DeleteRole elimina un rol propio sin personal activo.
func (s *Service) DeleteRole(id uint) error {
	r, err := s.loadRestaurantRole(id)
	if err != nil {
		return err
	}
	if r.IsSystem {
		return ErrRoleSystem
	}
	var n int64
	s.db.Model(&database.TenantRestaurantStaff{}).Where("role_id = ? AND is_active = ?", id, true).Count(&n)
	if n > 0 {
		return ErrRoleInUse
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("role_id = ?", id).Delete(&database.TenantRolePermission{}).Error; err != nil {
			return err
		}
		if err := tx.Model(&database.TenantRestaurantStaff{}).Where("role_id = ?", id).Update("role_id", nil).Error; err != nil {
			return err
		}
		return tx.Delete(&database.TenantRole{}, id).Error
	})
}

// AssignRole asigna un rol Tukichef al personal de un usuario (roleID 0 = volver a la plantilla por tipo).
// Fija employee_type = tipo base del rol y recalcula los flags de acceso.
func (s *Service) AssignRole(userID, roleID uint) error {
	if roleID == 0 {
		// Volver al rol «de fábrica» de su tipo (ya no existe la plantilla sin rol).
		var st database.TenantRestaurantStaff
		if err := s.db.Where("user_id = ?", userID).First(&st).Error; err != nil {
			return err
		}
		if err := s.assignSystemRoleOfType(st.ID, normalizeEmployeeType(st.EmployeeType)); err != nil {
			return err
		}
		return s.BumpPermCacheVersion()
	}
	r, err := s.loadRestaurantRole(roleID)
	if err != nil {
		return err
	}
	if err := s.guardTenantOwnerRestaurantRoleChange(userID, r.BaseType); err != nil {
		return err
	}
	keys, err := s.roleKeys(roleID)
	if err != nil {
		return err
	}
	has := map[string]bool{}
	for _, k := range keys {
		has[k] = true
	}
	res := s.db.Model(&database.TenantRestaurantStaff{}).Where("user_id = ?", userID).Updates(map[string]interface{}{
		"role_id":         roleID,
		"employee_type":   normalizeEmployeeType(r.BaseType),
		"can_charge":      has[restaurantperm.OrdersCharge],
		"can_open_table":  has[restaurantperm.TablesOpen],
		"kitchen_access":  has[restaurantperm.KitchenView],
		"delivery_access": has[restaurantperm.DeliveryView],
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errors.New("el usuario no tiene perfil de restaurante")
	}
	return s.BumpPermCacheVersion()
}

// RestoreSystemRole devuelve un rol de sistema a sus permisos originales.
func (s *Service) RestoreSystemRole(id uint) (*RoleItem, error) {
	r, err := s.loadRestaurantRole(id)
	if err != nil {
		return nil, err
	}
	if !r.IsSystem {
		return nil, ErrRoleNotSystem
	}
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		return s.setRoleKeys(tx, id, restaurantperm.SystemRoleKeys(r.BaseType))
	}); err != nil {
		return nil, err
	}
	_ = s.BumpPermCacheVersion()
	return s.getRoleItem(id)
}
