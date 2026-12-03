// Package committed: lo que el restaurante ya pidió y todavía no cobró. Es la «reserva» de stock: no se guarda aparte, se calcula de
// las comandas vivas, así que anular o cobrar la libera sola. Solo depende de la BD para que ventas y restaurante puedan usarlo.
package committed

import (
	"fmt"
	"os"
	"strings"
	"time"

	"tukifac/internal/stockavailability"
	"tukifac/pkg/database"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const sessionOpen = "open"

// ReservationWindow: una comanda solo reserva stock mientras sea reciente. Un pedido que nadie cobró ni anuló en medio día es un
// pedido olvidado: seguir reservándolo dejaba sin vender productos que sí hay (empresas con pedidos abiertos de meses atrás).
const ReservationWindow = 12 * time.Hour

// reservationsOff: interruptor de emergencia del servidor. STOCK_RESERVATIONS=off deja de restar lo comandado (se compara solo con
// el saldo real) en todas las empresas, sin migrar ni desplegar nada.
func reservationsOff() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("STOCK_RESERVATIONS")), "off")
}

// Source implementa stockavailability.CommittedSource con las comandas de las sesiones abiertas.
type Source struct{}

func ready(db *gorm.DB) bool {
	return database.CachedSchemaProbe(db, "table:tenant_comandas+tenant_table_sessions", func() bool {
		m := db.Migrator()
		return m.HasTable(&database.TenantComanda{}) && m.HasTable(&database.TenantTableSession{})
	})
}

func live(db *gorm.DB, branchID uint) *gorm.DB {
	return db.Table("tenant_comandas AS c").
		Joins("JOIN tenant_table_sessions AS s ON s.id = c.session_id").
		Where("s.status = ? AND s.branch_id = ? AND c.cancelled_at IS NULL AND c.billed_at IS NULL AND c.product_id IS NOT NULL"+
			" AND c.created_at >= ?",
			sessionOpen, branchID, time.Now().Add(-ReservationWindow))
}

// Committed devuelve las comandas sin cobrar ni anular de las sesiones abiertas de la sucursal.
func (Source) Committed(db *gorm.DB, branchID uint) ([]stockavailability.Committed, error) {
	if reservationsOff() || !ready(db) {
		return nil, nil
	}
	var rows []struct {
		ProductID      uint
		PresentationID *uint
		Quantity       float64
		SessionID      uint
		TableID        *uint
		OrderCode      string
	}
	err := live(db, branchID).
		Select("c.product_id, c.presentation_id, c.quantity, c.session_id, s.table_id, s.order_code").
		Order("c.id").Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	var tableIDs []uint
	for _, r := range rows {
		if r.TableID != nil {
			tableIDs = append(tableIDs, *r.TableID)
		}
	}
	tables := map[uint]string{}
	if len(tableIDs) > 0 {
		var list []database.TenantRestaurantTable
		if err := db.Select("id", "name").Where("id IN ?", tableIDs).Find(&list).Error; err != nil {
			return nil, err
		}
		for _, t := range list {
			tables[t.ID] = t.Name
		}
	}
	out := make([]stockavailability.Committed, 0, len(rows))
	for _, r := range rows {
		line := stockavailability.Committed{SessionID: r.SessionID}
		line.ProductID, line.Quantity = r.ProductID, r.Quantity
		if r.PresentationID != nil {
			line.PresentationID = *r.PresentationID
		}
		var table string
		if r.TableID != nil {
			table = tables[*r.TableID]
		}
		switch {
		case table != "":
			if !strings.HasPrefix(strings.ToLower(table), "mesa") {
				table = "mesa " + table
			}
			line.Label = table
		case r.OrderCode != "":
			line.Label = r.OrderCode // «P-…»: ya se lee como un pedido
		default:
			line.Label = fmt.Sprintf("pedido #%d", r.SessionID)
		}
		out = append(out, line)
	}
	return out, nil
}

// HasOpenOrders: si la sucursal tiene algo comprometido.
func HasOpenOrders(db *gorm.DB, branchID uint) (bool, error) {
	if reservationsOff() || !ready(db) {
		return false, nil
	}
	var ids []uint
	err := live(db, branchID).Select("c.id").Limit(1).Scan(&ids).Error
	return len(ids) > 0, err
}

// FenceTx serializa, hasta el fin de la transacción, a quienes comprometen o consumen stock en la sucursal: bloquea en exclusiva la
// fila del correlativo diario de pedidos (creándola si falta), sin avanzarlo. El envío de comandas pasa por aquí para numerar.
//
// Debe llamarse ANTES de la primera lectura normal de la transacción: con REPEATABLE READ, así la consulta de lo comprometido que
// viene después ve lo que otros ya confirmaron.
//
// Es una sola sentencia a propósito: «leer con FOR UPDATE y crear si no está» deja a dos transacciones con bloqueos de hueco sobre la
// fila que aún no existe y terminan en deadlock (pasaba con los dos primeros pedidos del día).
func FenceTx(tx *gorm.DB, branchID uint, day string) error {
	row := database.TenantBranchDailyComandaCounter{BranchID: branchID, BusinessDate: day}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "branch_id"}, {Name: "business_date"}},
		DoUpdates: clause.Assignments(map[string]interface{}{"last_number": gorm.Expr("last_number")}),
	}).Create(&row).Error
}

// Day: clave de día de negocio del correlativo (hora local).
func Day(at time.Time) string { return at.Format("20060102") }
