package service

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"tukifac/pkg/database"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// resolveManualDestination decide a dónde va un ingreso/egreso manual: nil = caja (solo el efectivo), o la cuenta bancaria/billetera.
//
// Antes, un método no efectivo sin cuenta (o que no existe en la empresa) se guardaba en silencio como movimiento de CAJA: el
// dinero no salía de ninguna cuenta y quedaba cargado a la caja. Ahora se rechaza, igual que en ventas y compras.
func (s *CashBankService) resolveManualDestination(movType, paymentMethod string, accountID *uint) (*database.TenantBankAccount, error) {
	chosen := accountID != nil && *accountID > 0
	if IsCashPaymentMethod(paymentMethod) {
		if chosen {
			return nil, errors.New("el efectivo siempre se registra en la caja; no admite una cuenta bancaria")
		}
		return nil, nil
	}
	name := paymentMethod
	pm, err := s.GetPaymentMethodByCode(paymentMethod)
	if err != nil {
		return nil, err
	}
	if pm != nil {
		name = pm.Name
		if movType == "expense" && pm.AppliesTo == "income" {
			return nil, fmt.Errorf("el método «%s» solo sirve para cobros (ingresos), no para pagos", pm.Name)
		}
		if movType == "income" && pm.AppliesTo == "expense" {
			return nil, fmt.Errorf("el método «%s» solo sirve para pagos (egresos), no para cobros", pm.Name)
		}
	}
	if chosen {
		return s.ValidatePaymentDestinationAccount(nil, *accountID)
	}
	acc, err := s.resolveAccountForPaymentMethod(paymentMethod)
	if err != nil {
		return nil, err
	}
	if acc == nil {
		return nil, fmt.Errorf("el método de pago «%s» no tiene una cuenta bancaria configurada: vincúlelo a una cuenta en Caja → Métodos de pago", name)
	}
	return acc, nil
}

// manualMovementRow datos de un movimiento manual ya validado. account nil = caja.
type manualMovementRow struct {
	id            uint // 0 = nuevo; al editar se conserva el id
	sessionID     uint
	userID        uint
	movType       string
	category      string
	reference     string
	paymentMethod string
	amount        float64
	notes         string
	contactID     *uint
	account       *database.TenantBankAccount
	at            time.Time
}

// createManualMovement graba el movimiento en EXACTAMENTE un destino (caja o cuenta) y, si es cuenta, mueve su saldo.
func createManualMovement(tx *gorm.DB, r manualMovementRow) error {
	if r.account == nil {
		return tx.Create(&database.TenantCashMovement{
			ID: r.id, CashSessionID: r.sessionID, Type: r.movType, Amount: r.amount, PaymentMethod: r.paymentMethod,
			Category: r.category, Reference: r.reference, Notes: r.notes, UserID: r.userID, ContactID: r.contactID,
			CreatedAt: r.at,
		}).Error
	}
	if err := requireRateForManualUSD(r.account, r.at); err != nil {
		return err
	}
	desc := "Caja: " + r.category
	if r.reference != "" {
		desc += " " + r.reference
	}
	bankType, delta := "debit", -r.amount
	if r.movType == "income" {
		bankType, delta = "credit", r.amount
	}
	sessionID := r.sessionID
	bm := database.TenantBankMovement{
		ID: r.id, BankAccountID: r.account.ID, Type: bankType, Amount: r.amount, Description: desc, Reference: r.reference,
		Category: r.category, Notes: r.notes, PaymentMethod: r.paymentMethod, Date: r.at, UserID: r.userID,
		CashSessionID: &sessionID, ContactID: r.contactID, CreatedAt: r.at,
	}
	if err := tx.Create(&bm).Error; err != nil {
		return err
	}
	return applyBankDelta(tx, r.account.ID, &bm, delta, true)
}

// lockCashSession lee la sesión bloqueándola hasta el fin de la transacción: un cierre simultáneo espera.
func lockCashSession(tx *gorm.DB, sessionID uint) (*database.TenantCashSession, error) {
	var session database.TenantCashSession
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&session, sessionID).Error; err != nil {
		return nil, errors.New("sesión de caja no encontrada")
	}
	return &session, nil
}

// bankMovementMethod método de un movimiento bancario: el elegido (manuales, V205) o el que corresponde a su cuenta.
func bankMovementMethod(m database.TenantBankMovement, byAccount map[uint]string) string {
	if strings.TrimSpace(m.PaymentMethod) != "" {
		return m.PaymentMethod
	}
	return byAccount[m.BankAccountID]
}

// ExpenseUpdate nuevos datos de un egreso manual.
type ExpenseUpdate struct {
	Category             string
	Reference            string
	PaymentMethod        string
	Amount               float64
	Notes                string
	ContactID            *uint
	DestinationAccountID *uint
}

// UpdateManualExpense corrige un egreso manual mientras su caja siga abierta. Puede cambiar de método (y pasar de caja a cuenta o
// al revés): se deshace el efecto del original y se graba el nuevo en una sola transacción. Conserva fecha, usuario y sesión, y el
// id cuando no cambia de tabla. kind: "cash" o "bank" (ver ReverseManualMovement).
func (s *CashBankService) UpdateManualExpense(kind string, movementID uint, in ExpenseUpdate) error {
	if in.Amount <= 0 {
		return errors.New("el monto debe ser mayor a cero")
	}
	if kind != "cash" && kind != "bank" {
		return errors.New("tipo de movimiento inválido")
	}
	if in.ContactID != nil && *in.ContactID > 0 {
		var contact database.TenantContact
		if err := s.db.First(&contact, *in.ContactID).Error; err != nil {
			return errors.New("contacto no encontrado")
		}
	} else {
		in.ContactID = nil
	}
	acc, err := s.resolveManualDestination("expense", in.PaymentMethod, in.DestinationAccountID)
	if err != nil {
		return err
	}

	return s.db.Transaction(func(tx *gorm.DB) error {
		var (
			oldCash           database.TenantCashMovement
			oldBank           database.TenantBankMovement
			sessionID, userID uint
			at                time.Time
			table             = "tenant_cash_movements"
			linked, isExpense bool
			isReversal        bool
		)
		if kind == "cash" {
			if err := tx.First(&oldCash, movementID).Error; err != nil {
				return errors.New("movimiento no encontrado")
			}
			sessionID, userID, at = oldCash.CashSessionID, oldCash.UserID, oldCash.CreatedAt
			linked = oldCash.SaleID != nil || oldCash.PurchaseID != nil || oldCash.TransferID != nil
			isExpense, isReversal = oldCash.Type == "expense", oldCash.ReversalOfID != nil
		} else {
			table = "tenant_bank_movements"
			if err := tx.First(&oldBank, movementID).Error; err != nil {
				return errors.New("movimiento no encontrado")
			}
			if oldBank.CashSessionID == nil {
				return errors.New("este movimiento no pertenece a una caja")
			}
			sessionID, userID, at = *oldBank.CashSessionID, oldBank.UserID, oldBank.CreatedAt
			linked = oldBank.SaleID != nil || oldBank.PurchaseID != nil || oldBank.TransferID != nil
			isExpense, isReversal = oldBank.Type == "debit", oldBank.ReversalOfID != nil
		}
		if linked {
			return errors.New("este movimiento pertenece a una venta, compra o transferencia; no se edita desde aquí")
		}
		if !isExpense || isReversal {
			return errors.New("solo se pueden editar egresos")
		}
		session, err := lockCashSession(tx, sessionID)
		if err != nil {
			return err
		}
		if session.Status != "open" {
			return errors.New("no se puede editar un egreso de una caja cerrada")
		}
		voided, err := movementAlreadyReversed(tx, table, movementID)
		if err != nil {
			return err
		}
		if voided {
			return errors.New("no se puede editar un egreso anulado")
		}

		row := manualMovementRow{
			sessionID: sessionID, userID: userID, movType: "expense", category: in.Category, reference: in.Reference,
			paymentMethod: in.PaymentMethod, amount: in.Amount, notes: in.Notes, contactID: in.ContactID, account: acc, at: at,
		}
		if kind == "cash" {
			if err := tx.Delete(&database.TenantCashMovement{}, movementID).Error; err != nil {
				return err
			}
			if acc == nil {
				row.id = movementID
			}
		} else {
			// Devolver a la cuenta lo que el original le había descontado.
			if err := applyBankDelta(tx, oldBank.BankAccountID, &oldBank, oldBank.Amount, false); err != nil {
				return err
			}
			if err := tx.Delete(&database.TenantBankMovement{}, movementID).Error; err != nil {
				return err
			}
			if acc != nil {
				row.id = movementID
			}
		}
		return createManualMovement(tx, row)
	})
}

// enrichManualMovementRows completa en las filas manuales del reporte si están anuladas y si su caja sigue abierta.
func (s *CashBankService) enrichManualMovementRows(rows []MovementReportRow) {
	ids := map[string][]uint{}
	sessionIDs := map[uint]struct{}{}
	for _, r := range rows {
		if r.ManualKind != "" {
			ids[r.ManualKind] = append(ids[r.ManualKind], r.ManualID)
			sessionIDs[r.CashSessionID] = struct{}{}
		}
	}
	if len(sessionIDs) == 0 {
		return
	}
	var open []uint
	s.db.Model(&database.TenantCashSession{}).Where("id IN ? AND status = ?", keysUint(sessionIDs), "open").Pluck("id", &open)
	isOpen := map[uint]bool{}
	for _, id := range open {
		isOpen[id] = true
	}
	voided := map[string]map[uint]bool{}
	for kind, list := range ids {
		table := "tenant_cash_movements"
		if kind == "bank" {
			table = "tenant_bank_movements"
		}
		var reversed []uint
		s.db.Table(table).Where("reversal_of_id IN ?", list).Pluck("reversal_of_id", &reversed)
		voided[kind] = map[uint]bool{}
		for _, id := range reversed {
			voided[kind][id] = true
		}
	}
	for i := range rows {
		if r := &rows[i]; r.ManualKind != "" {
			r.SessionOpen = isOpen[r.CashSessionID]
			r.Voided = voided[r.ManualKind][r.ManualID]
		}
	}
}
