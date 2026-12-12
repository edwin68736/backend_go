package tenantmigrations

import (
	"fmt"

	"tukifac/pkg/database"

	"gorm.io/gorm"
)

// V206BranchUbigeo agrega tenant_branches.ubigeo (distrito de la dirección de la sucursal, para imprimir «Departamento - Distrito»
// después de ella en comprobantes y cotizaciones). Solo agrega la columna: las sucursales existentes quedan sin ubigeo.
type V206BranchUbigeo struct{}

func (V206BranchUbigeo) Version() int { return 206 }
func (V206BranchUbigeo) Name() string { return "branch_ubigeo" }

func (V206BranchUbigeo) Up(db *gorm.DB) error {
	if db.Migrator().HasColumn(&database.TenantBranch{}, "Ubigeo") {
		return nil
	}
	if err := db.Migrator().AddColumn(&database.TenantBranch{}, "Ubigeo"); err != nil {
		return fmt.Errorf("agregar tenant_branches.ubigeo: %w", err)
	}
	return nil
}
