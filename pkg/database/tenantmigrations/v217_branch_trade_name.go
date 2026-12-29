package tenantmigrations

import (
	"fmt"

	"tukifac/pkg/database"

	"gorm.io/gorm"
)

// V217BranchTradeName agrega tenant_branches.trade_name (nombre comercial propio de la sucursal en sus comprobantes).
// Solo agrega la columna: las sucursales existentes quedan vacías y siguen saliendo con el nombre comercial de la empresa.
type V217BranchTradeName struct{}

func (V217BranchTradeName) Version() int { return 217 }
func (V217BranchTradeName) Name() string { return "branch_trade_name" }

func (V217BranchTradeName) Up(db *gorm.DB) error {
	if db.Migrator().HasColumn(&database.TenantBranch{}, "TradeName") {
		return nil
	}
	if err := db.Migrator().AddColumn(&database.TenantBranch{}, "TradeName"); err != nil {
		return fmt.Errorf("agregar tenant_branches.trade_name: %w", err)
	}
	return nil
}
