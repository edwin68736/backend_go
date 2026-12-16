package service

import (
	"testing"
	"time"

	"tukifac/pkg/database"
	"tukifac/pkg/tax"
)

// «Por consumo»: el texto queda en la venta (de ahí lo toma print_data) por los dos caminos de cobro, la venta conserva sus ítems
// detallados, y sin texto la venta sigue siendo normal.
func TestPOSCheckout_ConsumoQuedaEnLaVenta(t *testing.T) {
	for _, tc := range []struct {
		name, orderType, text, want string
	}{
		{"venta directa", OrderTypeQuickSale, "  Consumo   del  menú ", "Consumo del menú"},
		{"para llevar (BillTable)", OrderTypeTakeaway, "CONSUMO", "CONSUMO"},
		{"venta directa detallada", OrderTypeQuickSale, "", ""},
		{"BillTable detallada", OrderTypeTakeaway, "  ", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, f := setupDirectCheckoutDB(t)
			series := seedDirectSeries(t, db)
			aguaID := f.Agua.ID
			in := directCheckoutInput(f, []NewOrderItem{{ProductID: &aguaID, Quantity: 2}}, series)
			in.OrderType, in.PrintConsumptionLabel, in.IssueDate = tc.orderType, tc.text, time.Now()
			in.Payments = []PaymentInput{{Method: "cash", Amount: 40}}

			sale, err := NewRestaurantPOSCheckoutService(db).Checkout(in, tax.LoadFromDB(db))
			if err != nil {
				t.Fatal(err)
			}
			var got database.TenantSale
			if err := db.First(&got, sale.ID).Error; err != nil {
				t.Fatal(err)
			}
			if got.PrintConsumptionLabel != tc.want {
				t.Fatalf("print_consumption_label: got %q, want %q", got.PrintConsumptionLabel, tc.want)
			}
			var n int64
			db.Model(&database.TenantSaleItem{}).Where("sale_id = ?", sale.ID).Count(&n)
			if n == 0 {
				t.Fatal("la venta debe conservar sus ítems detallados")
			}
		})
	}
}
