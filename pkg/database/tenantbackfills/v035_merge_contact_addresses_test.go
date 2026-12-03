package tenantbackfills

import (
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

type tcontactAddr struct {
	ID              uint `gorm:"primaryKey"`
	Type            string
	DocType         string
	DocNumber       string
	Active          bool
	IsDefaultWalkin bool `gorm:"column:is_default_walk_in"`
	Address         string
	Ubigeo          string
	Country         string
	DeletedAt       *string
}

func (tcontactAddr) TableName() string { return "tenant_contacts" }

type taddress struct {
	ID          uint `gorm:"primaryKey"`
	ContactID   uint
	Address     string
	Ubigeo      string
	Country     string
	IsPrimary   bool
	PrimaryFlag *int
	DeletedAt   *string
}

func (taddress) TableName() string { return "tenant_contact_addresses" }

// Al fusionar un duplicado, sus direcciones pasan al contacto que queda como NO principales (sin repetir las que ya tiene) y,
// si el que queda no tenía ninguna, la primera es su principal y su espejo la refleja.
func TestV035_MueveLasDireccionesDelDuplicado(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&tcontactAddr{}, &taddress{}, &tsaleLink{}, &tcontactPerson{}); err != nil {
		t.Fatal(err)
	}
	one := 1
	// Grupo 1: el activo ya tiene principal X; el duplicado tiene X (repetida) y Y.
	db.Create(&tcontactAddr{ID: 1, Type: "customer", DocType: "RUC", DocNumber: "1", Active: true, Address: "X", Ubigeo: "150101"})
	db.Create(&tcontactAddr{ID: 2, Type: "customer", DocType: "RUC", DocNumber: "1", Active: false})
	db.Create(&taddress{ID: 10, ContactID: 1, Address: "X", Ubigeo: "150101", IsPrimary: true, PrimaryFlag: &one})
	db.Create(&taddress{ID: 20, ContactID: 2, Address: "X", Ubigeo: "150101", IsPrimary: true, PrimaryFlag: &one})
	db.Create(&taddress{ID: 21, ContactID: 2, Address: "Y", Ubigeo: "150102"})
	// Grupo 2: el activo no tiene direcciones; el duplicado tiene Z.
	db.Create(&tcontactAddr{ID: 3, Type: "customer", DocType: "RUC", DocNumber: "2", Active: true})
	db.Create(&tcontactAddr{ID: 4, Type: "customer", DocType: "RUC", DocNumber: "2", Active: false})
	db.Create(&taddress{ID: 30, ContactID: 4, Address: "Z", Ubigeo: "150103", Country: "US", IsPrimary: true, PrimaryFlag: &one})

	if err := (V035MergeDuplicateContacts{}).Run(db); err != nil {
		t.Fatal(err)
	}
	var g1 []taddress
	db.Where("contact_id = ?", 1).Order("id").Find(&g1)
	if len(g1) != 2 || g1[0].ID != 10 || !g1[0].IsPrimary || g1[1].ID != 21 || g1[1].IsPrimary || g1[1].PrimaryFlag != nil {
		t.Fatalf("grupo 1: %+v", g1)
	}
	var stayed taddress
	db.First(&stayed, 20)
	if stayed.ContactID != 2 {
		t.Fatalf("la repetida debía quedarse con el duplicado: %+v", stayed)
	}
	var g2 []taddress
	db.Where("contact_id = ?", 3).Find(&g2)
	if len(g2) != 1 || !g2[0].IsPrimary || g2[0].PrimaryFlag == nil || g2[0].Address != "Z" {
		t.Fatalf("grupo 2: %+v", g2)
	}
	var c3 tcontactAddr
	db.First(&c3, 3)
	if c3.Address != "Z" || c3.Ubigeo != "150103" || c3.Country != "US" {
		t.Fatalf("espejo del grupo 2: %+v", c3)
	}
}
