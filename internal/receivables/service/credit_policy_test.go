package service

import (
	"strings"
	"testing"
	"time"

	"tukifac/pkg/database"

	"gorm.io/gorm"
)

func seedCreditContact(t *testing.T, limit float64, blockOverdue bool) (*database.TenantContact, func(total float64, due time.Time, branch uint)) {
	t.Helper()
	db := setupReceivableCollectionSessionTestDB(t)
	if err := db.AutoMigrate(&database.TenantContact{}); err != nil {
		t.Fatal(err)
	}
	c := &database.TenantContact{Type: "customer", DocType: "6", DocNumber: "20123456789", BusinessName: "Cliente SA", Active: true,
		CreditLimit: limit, CreditBlockOverdue: blockOverdue}
	if err := db.Create(c).Error; err != nil {
		t.Fatal(err)
	}
	n := 0
	addSale := func(total float64, due time.Time, branch uint) {
		n++
		s := &database.TenantSale{BranchID: branch, UserID: 1, ContactID: &c.ID, Number: "F001-" + string(rune('0'+n)), DocType: "FACTURA",
			Total: total, Status: "credit", PaymentConditionCode: "credit", IssueDate: time.Now().AddDate(0, 0, -40), DueDate: &due}
		if err := db.Create(s).Error; err != nil {
			t.Fatal(err)
		}
	}
	testCreditDB = db
	return c, addSale
}

var testCreditDB *gorm.DB

func TestCheckCustomerCredit_Limit(t *testing.T) {
	c, add := seedCreditContact(t, 1000, false)
	future := time.Now().AddDate(0, 0, 20)
	add(700, future, 1) // sucursal 1
	add(200, future, 2) // sucursal 2: el límite es del cliente, cuenta la deuda de TODAS las sucursales

	if err := CheckCustomerCredit(testCreditDB, c, 100); err != nil {
		t.Fatalf("900 + 100 = 1000 está dentro del límite: %v", err)
	}
	err := CheckCustomerCredit(testCreditDB, c, 101)
	if err == nil || !strings.Contains(err.Error(), "límite de crédito de S/ 1000.00") || !strings.Contains(err.Error(), "deuda actual S/ 900.00") {
		t.Fatalf("debe bloquear al superar el límite con el detalle: %v", err)
	}
}

func TestCheckCustomerCredit_SinPoliticaNoBloquea(t *testing.T) {
	c, add := seedCreditContact(t, 0, false)
	add(99999, time.Now().AddDate(0, 0, -30), 1) // muy vencida, pero el cliente no tiene política
	if err := CheckCustomerCredit(testCreditDB, c, 500000); err != nil {
		t.Fatalf("sin límite ni bloqueo por mora no se valida nada: %v", err)
	}
	if err := CheckCustomerCredit(testCreditDB, nil, 10); err != nil {
		t.Fatalf("sin contacto no se valida: %v", err)
	}
	c.IsDefaultWalkIn = true
	c.CreditLimit = 1
	if err := CheckCustomerCredit(testCreditDB, c, 10); err != nil {
		t.Fatalf("el cliente «Varios» no tiene política: %v", err)
	}
}

func TestCheckCustomerCredit_BloqueoPorMora(t *testing.T) {
	c, add := seedCreditContact(t, 0, true)
	add(50, time.Now().AddDate(0, 0, 10), 1) // por vencer: no bloquea
	if err := CheckCustomerCredit(testCreditDB, c, 10); err != nil {
		t.Fatalf("sin deuda vencida debe poder comprar a crédito: %v", err)
	}
	add(80, time.Now().AddDate(0, 0, -5), 2) // vencida (en otra sucursal)
	err := CheckCustomerCredit(testCreditDB, c, 10)
	if err == nil || !strings.Contains(err.Error(), "deuda vencida") {
		t.Fatalf("con deuda vencida debe bloquear: %v", err)
	}
}
