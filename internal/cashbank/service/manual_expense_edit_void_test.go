package service

import (
	"strings"
	"testing"
	"time"

	"tukifac/pkg/database"

	"gorm.io/gorm"
)

// Egresos de la pantalla cashbank/expenses: método elegido, edición y anulación solo con la caja abierta.

type expenseFixture struct {
	db      *gorm.DB
	svc     *CashBankService
	session database.TenantCashSession
	bcp     database.TenantBankAccount // la comparten dos métodos (Yape y Transferencia)
	bbva    database.TenantBankAccount
}

func newExpenseFixture(t *testing.T) *expenseFixture {
	t.Helper()
	f := &expenseFixture{db: setupMovementsReportManualTestDB(t)}
	f.svc = NewCashBankService(f.db)
	f.session = database.TenantCashSession{BranchID: 1, UserID: 1, OpenedBy: 1, Status: "open", OpenedAt: time.Now(), OpeningBalance: 500}
	f.bcp = database.TenantBankAccount{Name: "BCP", Type: "bank", Active: true, Balance: 1000}
	f.bbva = database.TenantBankAccount{Name: "BBVA", Type: "bank", Active: true, Balance: 1000}
	for _, m := range []interface{}{&f.session, &f.bcp, &f.bbva} {
		if err := f.db.Create(m).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, pm := range []database.TenantPaymentMethod{
		{Code: "cash", Name: "Efectivo", Active: true, DestinationType: "cash"},
		{Code: "yape_comercial", Name: "Yape Comercial", BankAccountID: &f.bcp.ID, Active: true, DestinationType: "bank_account"},
		{Code: "transferencia", Name: "Transferencia", BankAccountID: &f.bcp.ID, Active: true, DestinationType: "bank_account"},
		{Code: "huerfano", Name: "Huérfano", Active: true, DestinationType: "bank_account"},
	} {
		if err := f.db.Create(&pm).Error; err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *expenseFixture) add(t *testing.T, method string, amount float64) {
	t.Helper()
	if err := f.svc.AddMovement(f.session.ID, 1, "expense", "egreso_manual", "ref", method, amount, "", nil); err != nil {
		t.Fatal(err)
	}
}

// only devuelve el único egreso original (kind, id) según el reporte que usa la pantalla.
func (f *expenseFixture) only(t *testing.T) MovementReportRow {
	t.Helper()
	split, err := f.svc.ListMovementsReport(MovementReportFilters{SessionID: f.session.ID, MovementType: "expense"})
	if err != nil {
		t.Fatal(err)
	}
	rows := append(split.Cash.Data, split.Electronic.Data...)
	if len(rows) != 1 {
		t.Fatalf("egresos en el reporte = %d, quiere 1: %+v", len(rows), rows)
	}
	return rows[0]
}

// check efectivo esperado del arqueo y saldos de las cuentas.
func (f *expenseFixture) check(t *testing.T, cash, bcp, bbva float64) {
	t.Helper()
	if got := f.svc.getExpectedBalance(f.session.ID); got != cash {
		t.Errorf("efectivo esperado = %v, quiere %v", got, cash)
	}
	for _, w := range []struct {
		id   uint
		want float64
	}{{f.bcp.ID, bcp}, {f.bbva.ID, bbva}} {
		var a database.TenantBankAccount
		f.db.First(&a, w.id)
		if a.Balance != w.want {
			t.Errorf("saldo de %s = %v, quiere %v", a.Name, a.Balance, w.want)
		}
	}
}

func (f *expenseFixture) methodExpense(t *testing.T, method string) float64 {
	t.Helper()
	sum, err := f.svc.GetSessionBalanceSummary(f.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range sum.ByMethod {
		if m.Method == method {
			return m.Expense
		}
	}
	return 0
}

// El método elegido manda aunque comparta cuenta con otro: antes se mostraba el primero vinculado a la cuenta.
func TestExpense_affectsChosenMethod(t *testing.T) {
	f := newExpenseFixture(t)
	f.add(t, "transferencia", 80)
	f.check(t, 500, 920, 1000)
	if row := f.only(t); row.PaymentMethod != "transferencia" {
		t.Errorf("método en la lista = %q, quiere transferencia", row.PaymentMethod)
	}
	if got := f.methodExpense(t, "transferencia"); got != 80 {
		t.Errorf("balance por método transferencia = %v, quiere 80", got)
	}
	report, err := f.svc.GetSessionReport(f.session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.ExpenseDetail) != 1 || report.ExpenseDetail[0].PaymentMethod != "transferencia" || report.Totals.TotalExpense != 0 {
		t.Errorf("reporte de caja: detalle %+v, egreso en efectivo %v", report.ExpenseDetail, report.Totals.TotalExpense)
	}
}

// Un método sin cuenta (o inexistente) se rechaza: antes se guardaba en silencio como movimiento de caja.
func TestExpense_methodWithoutAccountIsRejected(t *testing.T) {
	f := newExpenseFixture(t)
	for _, method := range []string{"huerfano", "yape"} {
		err := f.svc.AddMovement(f.session.ID, 1, "expense", "egreso_manual", "", method, 10, "", nil)
		if err == nil || !strings.Contains(err.Error(), "no tiene una cuenta") {
			t.Errorf("%s: err = %v, quiere «no tiene una cuenta»", method, err)
		}
	}
	var cash, bank int64
	f.db.Model(&database.TenantCashMovement{}).Count(&cash)
	f.db.Model(&database.TenantBankMovement{}).Count(&bank)
	if cash != 0 || bank != 0 {
		t.Errorf("se grabaron movimientos: caja %d, banco %d", cash, bank)
	}
}

func TestExpense_editMovesMoneyBetweenCashAndAccounts(t *testing.T) {
	f := newExpenseFixture(t)
	f.add(t, "cash", 100)
	f.check(t, 400, 1000, 1000)

	edit := func(method string, amount float64, account *uint) {
		t.Helper()
		row := f.only(t)
		if !row.SessionOpen || row.Voided {
			t.Fatalf("fila no editable: %+v", row)
		}
		if err := f.svc.UpdateManualExpense(row.ManualKind, row.ManualID, ExpenseUpdate{
			Category: "gasto", Reference: "editado", PaymentMethod: method, Amount: amount, DestinationAccountID: account,
		}); err != nil {
			t.Fatal(err)
		}
	}
	date := f.only(t).Date

	edit("transferencia", 70, nil) // caja → cuenta
	f.check(t, 500, 930, 1000)
	edit("transferencia", 50, &f.bbva.ID) // otra cuenta
	f.check(t, 500, 1000, 950)
	bankID := f.only(t).ManualID
	edit("yape_comercial", 60, nil) // cuenta → cuenta
	f.check(t, 500, 940, 1000)
	if row := f.only(t); row.ManualID != bankID || row.PaymentMethod != "yape_comercial" || row.DocNumber != "editado" || !row.Date.Equal(date) {
		t.Errorf("editado = %+v", row)
	}
	edit("cash", 30, nil) // cuenta → caja
	f.check(t, 470, 1000, 1000)
	if row := f.only(t); row.ManualKind != "cash" || row.Amount != -30 {
		t.Errorf("tras volver a caja: %+v", row)
	}

	// Un error no deja nada a medias.
	row := f.only(t)
	if err := f.svc.UpdateManualExpense(row.ManualKind, row.ManualID, ExpenseUpdate{PaymentMethod: "huerfano", Amount: 5}); err == nil {
		t.Fatal("editar a un método sin cuenta debió fallar")
	}
	f.check(t, 470, 1000, 1000)
}

func TestExpense_voidReturnsMoneyOnce(t *testing.T) {
	for _, method := range []string{"cash", "transferencia"} {
		t.Run(method, func(t *testing.T) {
			f := newExpenseFixture(t)
			f.add(t, method, 40)
			row := f.only(t)
			if err := f.svc.ReverseManualMovement(nil, row.ManualKind, row.ManualID, 1, ""); err != nil {
				t.Fatal(err)
			}
			f.check(t, 500, 1000, 1000)
			if got := f.only(t); !got.Voided {
				t.Errorf("la fila no quedó marcada como anulada: %+v", got)
			}
			split, _ := f.svc.ListMovementsReport(MovementReportFilters{SessionID: f.session.ID})
			cancelledEx := split.Cash.Summary.CancelledExpensePEN + split.Electronic.Summary.CancelledExpensePEN
			cancelledIn := split.Cash.Summary.CancelledIncomePEN + split.Electronic.Summary.CancelledIncomePEN
			if cancelledEx != 40 || cancelledIn != 40 {
				t.Errorf("anulado: egreso %v, ingreso %v; quiere 40 y 40", cancelledEx, cancelledIn)
			}
			if err := f.svc.ReverseManualMovement(nil, row.ManualKind, row.ManualID, 1, ""); err == nil {
				t.Error("anular dos veces debió fallar")
			}
			if err := f.svc.UpdateManualExpense(row.ManualKind, row.ManualID, ExpenseUpdate{PaymentMethod: "cash", Amount: 1}); err == nil {
				t.Error("editar un egreso anulado debió fallar")
			}
			f.check(t, 500, 1000, 1000)
		})
	}
}

func TestExpense_closedSessionRejectsEditAndVoid(t *testing.T) {
	for _, method := range []string{"cash", "transferencia"} {
		t.Run(method, func(t *testing.T) {
			f := newExpenseFixture(t)
			f.add(t, method, 40)
			row := f.only(t)
			if err := f.db.Model(&f.session).Update("status", "closed").Error; err != nil {
				t.Fatal(err)
			}
			err := f.svc.UpdateManualExpense(row.ManualKind, row.ManualID, ExpenseUpdate{PaymentMethod: method, Amount: 1})
			if err == nil || !strings.Contains(err.Error(), "caja cerrada") {
				t.Errorf("editar con caja cerrada: %v", err)
			}
			if err := f.svc.ReverseManualMovement(nil, row.ManualKind, row.ManualID, 1, ""); err == nil {
				t.Error("anular con caja cerrada debió fallar")
			}
			if got := f.only(t); got.SessionOpen || got.Voided || got.Amount != -40 {
				t.Errorf("la fila cambió: %+v", got)
			}
		})
	}
}
