package handler

import (
	"fmt"
	"testing"

	"tukifac/pkg/database"
)

// PUT /cashbank/movements/:id: respeta la sucursal y el estado de la caja.
func TestExpenseUpdateAPI(t *testing.T) {
	db, s1, s2 := setupBranchIsolationDB(t)
	mv := database.TenantCashMovement{CashSessionID: s2.ID, Type: "expense", Amount: 10, PaymentMethod: "cash", Category: "gasto", UserID: 2}
	own := database.TenantCashMovement{CashSessionID: s1.ID, Type: "expense", Amount: 10, PaymentMethod: "cash", Category: "gasto", UserID: 1}
	for _, m := range []*database.TenantCashMovement{&mv, &own} {
		if err := db.Create(m).Error; err != nil {
			t.Fatal(err)
		}
	}
	app := newCashbankBranchApp(db)
	body := `{"kind":"cash","payment_method":"cash","amount":25,"category":"gasto"}`

	if code, resp := doCB(t, app, gerenteS1, "PUT", fmt.Sprintf("/cashbank/movements/%d", mv.ID), body); code != 404 {
		t.Errorf("editar egreso de otra sucursal: %d, quiere 404 (%s)", code, resp)
	}
	path := fmt.Sprintf("/cashbank/movements/%d", own.ID)
	if code, resp := doCB(t, app, gerenteS1, "PUT", path, body); code != 200 {
		t.Fatalf("editar egreso propio: %d (%s)", code, resp)
	}
	db.Model(&database.TenantCashSession{}).Where("id = ?", s1.ID).Update("status", "closed")
	if code, resp := doCB(t, app, gerenteS1, "PUT", path, `{"kind":"cash","payment_method":"cash","amount":99}`); code < 400 {
		t.Errorf("editar con caja cerrada: %d (%s)", code, resp)
	}
	var got database.TenantCashMovement
	db.First(&got, own.ID)
	if got.Amount != 25 {
		t.Errorf("monto = %v, quiere 25", got.Amount)
	}
}
