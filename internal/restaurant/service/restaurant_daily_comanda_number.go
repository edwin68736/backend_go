package service

import (
	"time"

	"tukifac/internal/restaurant/committed"
	"tukifac/pkg/database"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// reserveDailyComandaNumber asigna el próximo "Pedido #N" de la sucursal para el día de negocio
// actual (hora local) y lo incrementa de forma atómica. Debe llamarse dentro de una transacción
// abierta (tx), igual que docseries.ReserveNext.
//
// A diferencia del MAX(order_number)+1 por sesión de mesa que reemplaza, este contador es
// independiente de la mesa: una fila por sucursal+día, bloqueada con SELECT...FOR UPDATE. Esto
// importa porque el lock de AddOrder es sobre la fila de TenantTableSession (una mesa
// específica) — dos mesas distintas pidiendo al mismo instante no compiten por ese lock, así que
// un MAX() recalculado sobre toda la sucursal sí podría duplicar números bajo concurrencia real
// (varias mesas pidiendo a la vez es el caso normal de un restaurante).
func reserveDailyComandaNumber(tx *gorm.DB, branchID uint, at time.Time) (int, error) {
	day := committed.Day(at)
	// Crea o bloquea la fila del día en una sola sentencia (ver committed.FenceTx).
	if err := committed.FenceTx(tx, branchID, day); err != nil {
		return 0, err
	}

	var counter database.TenantBranchDailyComandaCounter
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("branch_id = ? AND business_date = ?", branchID, day).
		First(&counter).Error; err != nil {
		return 0, err
	}

	next := counter.LastNumber + 1
	if err := tx.Model(&counter).Update("last_number", next).Error; err != nil {
		return 0, err
	}
	return next, nil
}
