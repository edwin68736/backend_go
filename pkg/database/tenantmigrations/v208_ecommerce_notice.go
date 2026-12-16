package tenantmigrations

import (
	"fmt"

	"gorm.io/gorm"
)

type v208EcommerceSettings struct {
	ID            uint   `gorm:"primaryKey"`
	NoticeEnabled bool   `gorm:"column:notice_enabled;default:false"`
	NoticeMessage string `gorm:"column:notice_message;type:text"`
}

func (v208EcommerceSettings) TableName() string { return "tenant_ecommerce_settings" }

// V208EcommerceNotice agrega el aviso de la tienda virtual: notice_enabled (check) y notice_message
// (texto que el cliente final ve en un modal al entrar mientras el aviso esté activo). Las filas
// existentes quedan con el aviso desactivado. Idempotente: agrega solo la columna que falte.
type V208EcommerceNotice struct{}

func (V208EcommerceNotice) Version() int { return 208 }
func (V208EcommerceNotice) Name() string { return "ecommerce_notice" }

func (V208EcommerceNotice) Up(db *gorm.DB) error {
	mig := db.Migrator()
	if !mig.HasTable(&v208EcommerceSettings{}) {
		return nil
	}
	for _, f := range []string{"NoticeEnabled", "NoticeMessage"} {
		if mig.HasColumn(&v208EcommerceSettings{}, f) {
			continue
		}
		if err := mig.AddColumn(&v208EcommerceSettings{}, f); err != nil {
			return fmt.Errorf("add tenant_ecommerce_settings.%s: %w", f, err)
		}
	}
	return nil
}
