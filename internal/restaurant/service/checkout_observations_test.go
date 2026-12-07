package service

import (
	"testing"
	"time"

	"tukifac/pkg/database"
	"tukifac/pkg/tax"

	"gorm.io/gorm"
)

// La observación del cobro queda en el perfil fiscal de la venta (de ahí salen el CPE y la impresión),
// sin activar retención; sin texto no se crea perfil, como antes.
func TestPOSCheckout_ObservacionesQuedanEnPerfilFiscal(t *testing.T) {
	for _, tc := range []struct {
		name, orderType, text, want string
	}{
		{"venta directa", OrderTypeQuickSale, "  Cliente pide factura mañana  ", "Cliente pide factura mañana"},
		{"para llevar (BillTable)", OrderTypeTakeaway, "Sin cubiertos", "Sin cubiertos"},
		{"venta directa sin texto", OrderTypeQuickSale, "   ", ""},
		{"BillTable sin texto", OrderTypeTakeaway, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, f := setupDirectCheckoutDB(t)
			if err := db.AutoMigrate(&database.TenantSaleFiscalProfile{}, &database.TenantSaleFiscalObligation{}, &database.TenantSaleFiscalReference{}); err != nil {
				t.Fatal(err)
			}
			series := seedDirectSeries(t, db)
			aguaID := f.Agua.ID
			in := directCheckoutInput(f, []NewOrderItem{{ProductID: &aguaID, Quantity: 1}}, series)
			in.OrderType, in.FiscalObservations, in.IssueDate = tc.orderType, tc.text, time.Now()
			in.Payments = []PaymentInput{{Method: "cash", Amount: 20}}

			sale, err := NewRestaurantPOSCheckoutService(db).Checkout(in, tax.LoadFromDB(db))
			if err != nil {
				t.Fatal(err)
			}
			var profiles []database.TenantSaleFiscalProfile
			db.Where("sale_id = ?", sale.ID).Find(&profiles)
			if tc.want == "" {
				if len(profiles) != 0 {
					t.Fatalf("sin observación no debe crearse perfil fiscal: %+v", profiles)
				}
				return
			}
			if len(profiles) != 1 || profiles[0].FiscalObservations != tc.want || profiles[0].HasIgvRetention {
				t.Fatalf("perfil inesperado: %+v", profiles)
			}
		})
	}
}

func seedDirectSeries(t *testing.T, db *gorm.DB) uint {
	t.Helper()
	if err := db.AutoMigrate(&database.TenantSale{}, &database.TenantSaleItem{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.TenantCompanyConfig{SunatEnabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	series := database.TenantDocumentSeries{BranchID: 1, DocType: "Boleta", SunatCode: "03", Series: "B001", Correlative: 1, Active: true}
	if err := db.Create(&series).Error; err != nil {
		t.Fatal(err)
	}
	return series.ID
}
