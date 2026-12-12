package service

import (
	"testing"

	"tukifac/pkg/database"
)

// Los totales del reporte cubren TODO el filtro (no la página) y coinciden con la suma de las filas.
func TestReportTotals_SumaTodoElFiltroSinPaginarYCoincideConLasFilas(t *testing.T) {
	db := setupProductServiceTestDB(t)
	if err := db.AutoMigrate(&database.TenantProductPresentationStock{}); err != nil {
		t.Fatal(err)
	}
	svc := NewProductService(db)
	b1 := database.TenantBranch{Name: "Principal"}
	b2 := database.TenantBranch{Name: "Sucursal 2"}
	if err := db.Create(&b1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&b2).Error; err != nil {
		t.Fatal(err)
	}
	mk := func(code string, manage bool, sale, cost float64, q1, q2 float64) database.TenantProduct {
		p := database.TenantProduct{Code: code, Name: code, Type: "product", Unit: "NIU", Active: true,
			SalePrice: sale, PurchasePrice: cost, ManageStock: manage}
		if err := db.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
		if manage {
			for _, st := range []database.TenantProductStock{{ProductID: p.ID, BranchID: b1.ID, Quantity: q1}, {ProductID: p.ID, BranchID: b2.ID, Quantity: q2}} {
				if err := db.Create(&st).Error; err != nil {
					t.Fatal(err)
				}
			}
		}
		return p
	}
	mk("A", true, 10, 6, 5, 5)   // stock 10: costo 60, ganancia 40
	mk("B", true, 20, 15, 2, 0)  // stock 2: costo 30, ganancia 10
	mk("C", true, 8, 4, -3, 0)   // stock negativo: no suma
	mk("D", false, 50, 30, 0, 0) // sin inventario: no suma
	mk("E", true, 5, 6, 4, 0)    // ganancia unitaria negativa: stock 4 → costo 24, ganancia -4

	params := ProductListParams{ActiveOnly: true}
	tot, err := svc.ReportTotals(params)
	if err != nil {
		t.Fatal(err)
	}
	if tot.Products != 5 || tot.CostTotal != 114 || tot.ProfitTotal != 46 {
		t.Fatalf("totales: %+v (esperado products=5 costo=114 ganancia=46)", tot)
	}

	// Con paginación de 2 en 2 los totales siguen siendo los del filtro completo, y la suma de las páginas coincide.
	var sumCost, sumProfit float64
	for off := 0; off < 5; off += 2 {
		p := params
		p.Limit, p.Offset = 2, off
		rows, total, err := svc.ListReport(p)
		if err != nil || total != 5 {
			t.Fatalf("ListReport: total=%d err=%v", total, err)
		}
		for _, r := range rows {
			if !r.ManageStock {
				continue
			}
			q := r.StockTotal
			if q < 0 {
				q = 0
			}
			sumCost += r.PurchasePrice * q
			sumProfit += (r.SalePrice - r.PurchasePrice) * q
		}
		pt, err := svc.ReportTotals(p) // Limit/Offset del filtro se ignoran
		if err != nil || pt.CostTotal != 114 || pt.ProfitTotal != 46 || pt.Products != 5 {
			t.Fatalf("los totales no deben depender de la página: %+v err=%v", pt, err)
		}
	}
	if sumCost != tot.CostTotal || sumProfit != tot.ProfitTotal {
		t.Fatalf("suma de filas (%v, %v) ≠ totales (%v, %v)", sumCost, sumProfit, tot.CostTotal, tot.ProfitTotal)
	}

	// Filtro por sucursal 1: stock A=5, B=2, C=-3, E=4 → costo 30+30+24=84, ganancia 20+10-4=26.
	pb := params
	pb.BranchID = b1.ID
	tb, err := svc.ReportTotals(pb)
	if err != nil || tb.CostTotal != 84 || tb.ProfitTotal != 26 {
		t.Fatalf("totales sucursal 1: %+v err=%v", tb, err)
	}
}
