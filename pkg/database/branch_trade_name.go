package database

import (
	"strings"

	"gorm.io/gorm"
)

// BranchTradeName es el nombre comercial con el que emite una sucursal: el suyo si lo tiene, si no companyTradeName
// (el de la empresa). Una sucursal eliminada después sigue siendo la emisora de sus documentos (Unscoped).
func BranchTradeName(db *gorm.DB, branchID uint, companyTradeName string) string {
	if branchID > 0 {
		var b TenantBranch
		if db.Unscoped().Select("id", "trade_name").Where("id = ?", branchID).Limit(1).Find(&b).Error == nil {
			if t := strings.TrimSpace(b.TradeName); t != "" {
				return t
			}
		}
	}
	return companyTradeName
}
