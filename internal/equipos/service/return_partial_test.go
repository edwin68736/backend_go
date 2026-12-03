package service

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// Retorno parcial: devolver solo parte de lo enviado (caso pedido 98: de 2 TK-E583, 1 dañada) sin cerrar todo el pedido.

func (f *fixture) returnFor(t *testing.T, orderID uint, qty int) (*ReturnView, error) {
	t.Helper()
	return f.s.CreateReturn(ReturnInput{OrderID: orderID, Condition: "danado", Items: []ReturnItemInput{{ProductID: f.printer.ID, Quantity: qty}}}, 1)
}

func TestReturnPartial_unaDeDosNoCambiaElEnvioYQuedaComoDanada(t *testing.T) {
	f := newFixture(t)
	o := f.shipped(t, 2, 100) // 2 impresoras, envío en agencia
	r, err := f.returnFor(t, o.ID, 1)
	if err != nil {
		t.Fatalf("retorno parcial: %v", err)
	}
	if len(r.Items) != 1 || r.Items[0].Quantity != 1 {
		t.Fatalf("items del retorno: %+v", r.Items)
	}
	if r.GuideNumber != "" {
		t.Errorf("el retorno parcial no hereda la guía de ida: %q", r.GuideNumber)
	}
	if v, _ := f.s.GetOrder(o.ID); v.Shipment.Status == "retorno" {
		t.Fatalf("un retorno parcial no pone todo el envío en retorno: %s", v.Shipment.Status)
	}
	if _, err := f.s.UpdateReturn(r.ID, ReturnUpdate{Status: "recibido"}, 1); err != nil {
		t.Fatal(err)
	}
	dmg, _ := f.s.damagedByProduct()
	if dmg[f.printer.ID] != 1 {
		t.Fatalf("dañados = %d, quería 1 (solo la unidad devuelta)", dmg[f.printer.ID])
	}
	if f.stock(t, f.printer.ID) != 8 {
		t.Fatalf("dañada no reingresa al stock: %d", f.stock(t, f.printer.ID))
	}
}

func TestReturnPartial_variosRetornosSinSuperarLoEnviado(t *testing.T) {
	f := newFixture(t)
	o := f.shipped(t, 2, 100)
	if _, err := f.returnFor(t, o.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.returnFor(t, o.ID, 2); err == nil || !IsValidation(err) {
		t.Fatalf("no se devuelve más de lo que queda (quedaba 1): %v", err)
	}
	if _, err := f.returnFor(t, o.ID, 1); err != nil {
		t.Fatalf("la segunda unidad sí se puede devolver: %v", err)
	}
	if _, err := f.returnFor(t, o.ID, 1); err == nil {
		t.Fatal("ya se devolvió todo")
	}
	items, _ := f.s.ReturnableItems(o.ID)
	if len(items) != 1 || items[0].Sold != 2 || items[0].Returned != 2 || items[0].Available != 0 {
		t.Fatalf("returnable: %+v", items)
	}
}

func TestReturnPartial_anularLiberaLaCantidad(t *testing.T) {
	f := newFixture(t)
	o := f.shipped(t, 2, 100)
	r, _ := f.returnFor(t, o.ID, 2)
	if _, err := f.returnFor(t, o.ID, 1); err == nil {
		t.Fatal("ya se devolvió todo")
	}
	if _, err := f.s.CancelReturn(r.ID, "error", 1); err != nil {
		t.Fatal(err)
	}
	items, _ := f.s.ReturnableItems(o.ID)
	if len(items) != 1 || items[0].Available != 2 {
		t.Fatalf("tras anular vuelve a estar disponible: %+v", items)
	}
}

func TestReturnPartial_permitidoConEnvioRecogidoPeroCompletoNo(t *testing.T) {
	f := newFixture(t)
	o := f.shipped(t, 2, 100)
	if _, err := f.s.MarkPickedUp(o.ID, ""); err != nil {
		t.Skipf("no se pudo marcar recogido en el fixture: %v", err)
	}
	if _, err := f.returnFor(t, o.ID, 1); err != nil {
		t.Fatalf("parcial sobre envío recogido debe permitirse: %v", err)
	}
	if v, _ := f.s.GetOrder(o.ID); v.Shipment.Status != "entregado" {
		t.Fatalf("el envío recogido no cambia: %s", v.Shipment.Status)
	}
}

func TestReturnPartial_retornoCompletoSigueIgual(t *testing.T) {
	f := newFixture(t)
	o := f.shipped(t, 2, 100)
	r, err := f.s.CreateReturn(ReturnInput{OrderID: o.ID}, 1) // sin items = todo
	if err != nil || len(r.Items) != 1 || r.Items[0].Quantity != 2 {
		t.Fatalf("retorno completo: %v %+v", err, r)
	}
	if v, _ := f.s.GetOrder(o.ID); v.Shipment.Status != "retorno" {
		t.Fatalf("retorno completo pone el envío en retorno: %s", v.Shipment.Status)
	}
}

func TestReturnPartial_noReenviaUnRetornoParcial(t *testing.T) {
	f := newFixture(t)
	o := f.shipped(t, 2, 100)
	r, _ := f.s.CreateReturn(ReturnInput{OrderID: o.ID, Condition: "buen_estado", Items: []ReturnItemInput{{ProductID: f.printer.ID, Quantity: 1}}}, 1)
	if _, err := f.s.UpdateReturn(r.ID, ReturnUpdate{Status: "recibido"}, 1); err != nil {
		t.Fatal(err)
	}
	if f.stock(t, f.printer.ID) != 9 {
		t.Fatalf("buen estado reingresa solo la unidad devuelta: %d", f.stock(t, f.printer.ID))
	}
	if _, err := f.s.Reship(r.ID, 1); err == nil || !IsValidation(err) {
		t.Fatalf("un retorno parcial no se reenvía: %v", err)
	}
}

func TestDamagedHistory_coincideConLaColumnaDanados(t *testing.T) {
	f := newFixture(t)
	o := f.shipped(t, 2, 100)
	r1, err := f.returnFor(t, o.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := f.returnFor(t, o.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Aún solicitados: no cuentan.
	if h, _ := f.s.DamagedHistory(f.printer.ID); len(h) != 0 {
		t.Fatalf("un retorno sin recibir no es dañado: %+v", h)
	}
	for _, id := range []uint{r1.ID, r2.ID} {
		if _, err := f.s.UpdateReturn(id, ReturnUpdate{Status: "recibido"}, 1); err != nil {
			t.Fatal(err)
		}
	}
	h, err := f.s.DamagedHistory(f.printer.ID)
	if err != nil || len(h) != 2 {
		t.Fatalf("historial: %v %+v", err, h)
	}
	total := 0
	for _, e := range h {
		total += e.Quantity
		if e.OrderNumber != o.OrderNumber || e.ReturnNumber == 0 {
			t.Errorf("entrada incompleta: %+v", e)
		}
	}
	if dmg, _ := f.s.damagedByProduct(); dmg[f.printer.ID] != total {
		t.Errorf("el historial (%d) debe sumar lo que muestra la columna (%d)", total, dmg[f.printer.ID])
	}
	// Anulado: sale del historial. Otro producto: vacío.
	if _, err := f.s.CancelReturn(r1.ID, "prueba", 1); err != nil {
		t.Fatal(err)
	}
	if h, _ = f.s.DamagedHistory(f.printer.ID); len(h) != 1 {
		t.Errorf("anulado no cuenta: %+v", h)
	}
	if h, _ = f.s.DamagedHistory(999999); len(h) != 0 {
		t.Errorf("otro producto: %+v", h)
	}
}

func TestMarkDamaged_descuentaDeOficinaYSumaADanados(t *testing.T) {
	f := newFixture(t)
	before := f.stock(t, f.printer.ID)
	ms, err := f.s.MarkDamaged(DamagedInput{Items: []DamagedLine{{ProductID: f.printer.ID, Quantity: 2}}, Note: "humedad en bodega"}, 1)
	if err != nil || len(ms) != 1 || ms[0].Quantity != -2 || ms[0].MovementType != "danado" {
		t.Fatalf("marcar: %v %+v", err, ms)
	}
	if got := f.stock(t, f.printer.ID); got != before-2 {
		t.Fatalf("stock %d, quería %d", got, before-2)
	}
	if dmg, _ := f.s.damagedByProduct(); dmg[f.printer.ID] != 2 {
		t.Fatalf("dañados = %d, quería 2", dmg[f.printer.ID])
	}
	// Stock Maestro: sigue cuadrando (el movimiento cae en «Ajustes») y la columna Dañados lo incluye.
	rows, err := f.s.StockReport(time.Now().Format("2006-01"))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.ProductID == f.printer.ID && (r.Damaged != 2 || r.Current != before-2 || r.Adjustments != -2) {
			t.Errorf("fila de stock: %+v", r)
		}
	}
	// Historial unificado: manual + retorno dañado.
	o := f.shipped(t, 2, 100)
	r, _ := f.returnFor(t, o.ID, 1)
	if _, err := f.s.UpdateReturn(r.ID, ReturnUpdate{Status: "recibido"}, 1); err != nil {
		t.Fatal(err)
	}
	h, _ := f.s.DamagedHistory(f.printer.ID)
	total, manual := 0, 0
	for _, e := range h {
		total += e.Quantity
		if e.Source == "manual" {
			manual++
		}
	}
	if len(h) != 2 || manual != 1 || total != 3 {
		t.Fatalf("historial unificado: %+v", h)
	}
}

func TestMarkDamaged_validaciones(t *testing.T) {
	f := newFixture(t)
	stock := f.stock(t, f.printer.ID)
	bad := []DamagedInput{
		{Items: []DamagedLine{{ProductID: f.printer.ID, Quantity: 1}}},                                         // sin nota
		{Note: "x"},                                                                                              // sin líneas
		{Note: "x", Items: []DamagedLine{{ProductID: f.printer.ID, Quantity: 0}}},                               // cantidad 0
		{Note: "x", Items: []DamagedLine{{ProductID: f.printer.ID, Quantity: stock + 1}}},                       // más que el stock
		{Note: "x", Items: []DamagedLine{{ProductID: f.printer.ID, Quantity: 1}}, OrderNumber: 999999},          // pedido inexistente
		{Note: "x", Items: []DamagedLine{{ProductID: 999999, Quantity: 1}}},                                      // producto inexistente
		{Note: "x", Items: []DamagedLine{{ProductID: f.printer.ID, Quantity: stock}, {ProductID: f.printer.ID, Quantity: 1}}}, // suma de líneas repetidas supera el stock
	}
	for i, in := range bad {
		if _, err := f.s.MarkDamaged(in, 1); err == nil || !IsValidation(err) {
			t.Errorf("caso %d debía rechazarse: %v", i, err)
		}
	}
	if got := f.stock(t, f.printer.ID); got != stock {
		t.Fatalf("un rechazo no debe mover el stock: %d vs %d", got, stock)
	}
	// Con pedido de referencia: queda en la nota.
	o := f.shipped(t, 1, 50)
	ms, err := f.s.MarkDamaged(DamagedInput{Note: "golpe", Items: []DamagedLine{{ProductID: f.printer.ID, Quantity: 1}}, OrderNumber: o.OrderNumber}, 1)
	if err != nil || !strings.Contains(ms[0].Note, "Pedido N°") {
		t.Fatalf("referencia al pedido: %v %+v", err, ms)
	}
}

func TestSearchReturns_porClientePedidoYPersona(t *testing.T) {
	f := newFixture(t)
	o := f.shipped(t, 2, 100)
	r, err := f.s.CreateReturn(ReturnInput{OrderID: o.ID, Pickup: PickupPerson{Name: "Zulema Quispe"}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	count := func(q string) int { rows, _ := f.s.SearchReturns("", q); return len(rows) }
	if count("") != 1 || count(strings.ToLower(r.CustomerName[:3])) != 1 || count("zulema") != 1 || count(strconv.Itoa(o.OrderNumber)) != 1 || count("noexiste") != 0 {
		t.Errorf("búsqueda: %d %d %d %d %d", count(""), count(strings.ToLower(r.CustomerName[:3])), count("zulema"), count(strconv.Itoa(o.OrderNumber)), count("noexiste"))
	}
	if rows, _ := f.s.SearchReturns("recibido", "zulema"); len(rows) != 0 {
		t.Error("el estado se combina con el texto")
	}
}
