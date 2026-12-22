package service

import (
	"strings"
	"testing"

	"tukifac/pkg/database"
)

func TestNormalizeInitialSerials(t *testing.T) {
	cases := []struct {
		name    string
		qty     float64
		serials []string
		wantErr string
	}{
		{"ok", 2, []string{"A1", " B2 "}, ""},
		{"faltan series", 3, []string{"A1", "B2"}, "una serie por unidad"},
		{"sobran series", 1, []string{"A1", "B2"}, "una serie por unidad"},
		{"vacía", 2, []string{"A1", "  "}, "vacías"},
		{"repetida sin importar mayúsculas", 2, []string{"ab1", "AB1"}, "repetida"},
		{"cantidad con decimales", 1.5, []string{"A1"}, "unidades enteras"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, err := NormalizeInitialSerials(c.qty, c.serials)
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("error inesperado: %v", err)
				}
				if out[1] != "B2" && c.name == "ok" {
					t.Fatalf("no recortó espacios: %q", out)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("error = %v, quiere que contenga %q", err, c.wantErr)
			}
		})
	}
}

func TestRecordInitialStockWithSerials_StockYSeriesJuntos(t *testing.T) {
	db := setupKardexTestDB(t)
	var main database.TenantBranch
	db.Where("is_main = ?", true).First(&main)
	p := database.TenantProduct{Code: "SER-1", Name: "Celular", Type: "product", Unit: "NIU", ManageStock: true, ManageSeries: true, SalePrice: 500, Active: true}
	db.Create(&p)

	svc := NewInventoryService(db)
	if err := svc.RecordInitialStockWithSerials(p.ID, main.ID, []string{"SN-1", "SN-2", "SN-3"}, 1, ""); err != nil {
		t.Fatalf("RecordInitialStockWithSerials: %v", err)
	}

	var st database.TenantProductStock
	db.Where("product_id = ? AND branch_id = ?", p.ID, main.ID).First(&st)
	if st.Quantity != 3 {
		t.Fatalf("stock = %v, quiere 3", st.Quantity)
	}
	var serials []database.TenantProductSerial
	db.Where("product_id = ?", p.ID).Order("serial").Find(&serials)
	if len(serials) != 3 {
		t.Fatalf("series = %d, quiere 3", len(serials))
	}
	for _, s := range serials {
		if s.Status != "available" || s.BranchID != main.ID {
			t.Errorf("serie %s: estado %q sucursal %d", s.Serial, s.Status, s.BranchID)
		}
	}
}

func TestRecordInitialStockWithSerials_SerieExistenteNoDejaStockHuerfano(t *testing.T) {
	db := setupKardexTestDB(t)
	var main database.TenantBranch
	db.Where("is_main = ?", true).First(&main)
	p := database.TenantProduct{Code: "SER-2", Name: "Laptop", Type: "product", Unit: "NIU", ManageStock: true, ManageSeries: true, SalePrice: 3000, Active: true}
	db.Create(&p)
	db.Create(&database.TenantProductSerial{ProductID: p.ID, BranchID: main.ID, Serial: "DUP", Status: "available"})

	svc := NewInventoryService(db)
	err := svc.RecordInitialStockWithSerials(p.ID, main.ID, []string{"NUEVA", "DUP"}, 1, "")
	if err == nil || !strings.Contains(err.Error(), "ya existe") {
		t.Fatalf("error = %v, quiere «ya existe»", err)
	}
	var n int64
	db.Model(&database.TenantProductSerial{}).Where("product_id = ?", p.ID).Count(&n)
	if n != 1 {
		t.Errorf("series = %d, quiere 1 (la NUEVA no debe haber entrado)", n)
	}
	var st database.TenantProductStock
	db.Where("product_id = ? AND branch_id = ?", p.ID, main.ID).First(&st)
	if st.Quantity != 0 {
		t.Errorf("stock = %v, quiere 0: no debe quedar stock sin sus series", st.Quantity)
	}
}
