package tenantmigrations

import (
	"fmt"

	"gorm.io/gorm"
)

type v212Role struct {
	Product string `gorm:"column:product;size:20;not null;default:'tukifac';index:idx_tenant_roles_product"`
}

func (v212Role) TableName() string { return "tenant_roles" }

type v212Permission struct {
	Product string `gorm:"column:product;size:20;not null;default:'tukifac'"`
}

func (v212Permission) TableName() string { return "tenant_permissions" }

type v212Staff struct {
	RoleID *uint `gorm:"column:role_id;index:idx_tenant_restaurant_staff_role_id"`
}

func (v212Staff) TableName() string { return "tenant_restaurant_staff" }

// V212RoleProductScope separa roles y permisos por producto (Fase 1 de la separación Tukifac/Tukichef).
//
//   - tenant_roles.product y tenant_permissions.product ('tukifac' | 'tukichef'), default 'tukifac':
//     todo lo existente queda como ERP, igual que hoy.
//   - tenant_restaurant_staff.role_id NULL: NULL = el staff sigue usando la plantilla por employee_type
//     (comportamiento actual). Las fases siguientes lo llenan al asignar roles propios de Tukichef.
//   - El rol de sistema «Operativo Restaurante» pasa a product='tukichef'.
//
// Solo agrega columnas e índices y marca un rol; no cambia permisos ni lógica. Idempotente.
type V212RoleProductScope struct{}

func (V212RoleProductScope) Version() int { return 212 }
func (V212RoleProductScope) Name() string { return "role_product_scope" }

func (V212RoleProductScope) Up(db *gorm.DB) error {
	mig := db.Migrator()
	type col struct {
		model  interface{}
		table  string
		field  string
		column string
		index  string
	}
	for _, c := range []col{
		{&v212Role{}, "tenant_roles", "Product", "product", "idx_tenant_roles_product"},
		{&v212Permission{}, "tenant_permissions", "Product", "product", ""},
		{&v212Staff{}, "tenant_restaurant_staff", "RoleID", "role_id", "idx_tenant_restaurant_staff_role_id"},
	} {
		if !mig.HasTable(c.table) {
			continue // tenant sin ese módulo; el esquema base lo crea con la columna.
		}
		if !mig.HasColumn(c.model, c.column) {
			if err := mig.AddColumn(c.model, c.field); err != nil {
				return fmt.Errorf("add %s.%s: %w", c.table, c.column, err)
			}
		}
		if c.index != "" && !mig.HasIndex(c.model, c.index) {
			if err := mig.CreateIndex(c.model, c.index); err != nil {
				return fmt.Errorf("index %s: %w", c.index, err)
			}
		}
	}
	if mig.HasTable("tenant_roles") {
		if err := db.Exec(`UPDATE tenant_roles SET product = 'tukichef' WHERE name = 'Operativo Restaurante' AND product <> 'tukichef'`).Error; err != nil {
			return fmt.Errorf("marcar rol operativo: %w", err)
		}
	}
	return nil
}
