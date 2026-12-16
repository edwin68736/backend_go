package service

import (
	"fmt"
	"log"
	"math"

	salessvc "tukifac/internal/sales/service"
	"tukifac/pkg/branchscope"
	"tukifac/pkg/database"

	"gorm.io/gorm"
)

// La venta consulta esta política mediante salessvc.RegisterCreditCheck (no puede importar este paquete: receivables ya importa
// sales). El registro ocurre al enlazar el módulo de cuentas por cobrar.
func init() { salessvc.RegisterCreditCheck(CheckCustomerCredit) }

func creditMoney(v float64) string { return fmt.Sprintf("S/ %.2f", math.Round(v*100)/100) }

// CheckCustomerCredit aplica la política de crédito del cliente a una venta NUEVA a crédito por newCreditPEN soles:
//   - credit_block_overdue: si el cliente tiene deuda vencida, no se le vende a crédito hasta que regularice;
//   - credit_limit (S/, 0 = sin límite): deuda actual + esta venta no puede superar el límite.
//
// La deuda se mide en TODAS las sucursales (el límite es del cliente, no de una sucursal). Una falla técnica al medir la deuda no
// bloquea la venta (se registra y se deja pasar): la política no debe tumbar el cobro.
func CheckCustomerCredit(db *gorm.DB, contact *database.TenantContact, newCreditPEN float64) error {
	if contact == nil || contact.IsDefaultWalkIn || (contact.CreditLimit <= 0 && !contact.CreditBlockOverdue) {
		return nil
	}
	rs := NewReceivableService(branchscope.System(db, "política de crédito del cliente: deuda en todas las sucursales"))
	name := contact.BusinessName
	if name == "" {
		name = contact.TradeName
	}

	if contact.CreditBlockOverdue {
		_, overdue, err := rs.List(ListFilter{ContactID: contact.ID, Status: "overdue", Page: 1, PageSize: 1})
		if err != nil {
			log.Printf("[credit-policy] no se pudo medir la deuda vencida de %d: %v", contact.ID, err)
		} else if overdue > 0 {
			return fmt.Errorf("%s tiene %d comprobante(s) con deuda vencida: no se le puede vender a crédito hasta que regularice sus pagos", name, overdue)
		}
	}
	if contact.CreditLimit > 0 {
		stmt, err := rs.Statement(contact.ID, 0)
		if err != nil {
			log.Printf("[credit-policy] no se pudo medir la deuda de %d: %v", contact.ID, err)
			return nil
		}
		if stmt.TotalDue+newCreditPEN > contact.CreditLimit+0.009 {
			avail := contact.CreditLimit - stmt.TotalDue
			if avail < 0 {
				avail = 0
			}
			return fmt.Errorf("%s superaría su límite de crédito de %s: deuda actual %s, esta venta a crédito %s (disponible %s)",
				name, creditMoney(contact.CreditLimit), creditMoney(stmt.TotalDue), creditMoney(newCreditPEN), creditMoney(avail))
		}
	}
	return nil
}
