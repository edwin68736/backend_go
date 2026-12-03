package service

import (
	"os"
	"strings"
	"testing"

	"tukifac/pkg/database"
	"tukifac/pkg/database/tenantmigrations"

	"github.com/glebarez/sqlite"
	mysqldrv "gorm.io/driver/mysql"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// openAddressDB abre SQLite en memoria, o MySQL/MariaDB si TUKIFAC_TEST_MYSQL_DSN apunta a una BD cuyo nombre contenga «test»
// (se borran todas sus tablas). Para probar en modo estricto el DSN lleva sql_mode (ver el informe de la fase).
func openAddressDB(t *testing.T, withAddresses bool) *gorm.DB {
	t.Helper()
	cfg := &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)}
	var db *gorm.DB
	var err error
	if dsn := os.Getenv("TUKIFAC_TEST_MYSQL_DSN"); dsn != "" {
		db, err = gorm.Open(mysqldrv.Open(dsn), cfg)
		if err != nil {
			t.Fatal(err)
		}
		var name string
		db.Raw("SELECT DATABASE()").Scan(&name)
		if !strings.Contains(strings.ToLower(name), "test") {
			t.Fatalf("la prueba borra todas las tablas: BD %q", name)
		}
		var tables []string
		db.Raw("SELECT table_name FROM information_schema.tables WHERE table_schema = DATABASE()").Scan(&tables)
		if err := db.Connection(func(conn *gorm.DB) error {
			conn.Exec("SET FOREIGN_KEY_CHECKS = 0")
			defer conn.Exec("SET FOREIGN_KEY_CHECKS = 1")
			for _, tb := range tables {
				if err := conn.Exec("DROP TABLE `" + tb + "`").Error; err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	} else {
		db, err = gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), cfg)
		if err != nil {
			t.Fatal(err)
		}
	}
	models := []interface{}{&database.TenantContact{}, &database.TenantContactPerson{}}
	if withAddresses {
		models = append(models, &database.TenantContactAddress{})
	}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	return db
}

func isSQLite(db *gorm.DB) bool { return db.Dialector.Name() == "sqlite" }

func setupAddressDB(t *testing.T) *gorm.DB { return openAddressDB(t, true) }

func addrs(t *testing.T, db *gorm.DB, id uint) []database.TenantContactAddress {
	t.Helper()
	var rows []database.TenantContactAddress
	if err := db.Where("contact_id = ?", id).Order("id ASC").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

func mirror(t *testing.T, db *gorm.DB, id uint) (string, string, string) {
	t.Helper()
	var c database.TenantContact
	if err := db.Unscoped().First(&c, id).Error; err != nil {
		t.Fatal(err)
	}
	return c.Address, c.Ubigeo, c.Country
}

func onlyPrimary(t *testing.T, rows []database.TenantContactAddress) database.TenantContactAddress {
	t.Helper()
	var found []database.TenantContactAddress
	for _, r := range rows {
		if r.IsPrimary {
			found = append(found, r)
			if r.PrimaryFlag == nil || *r.PrimaryFlag != 1 {
				t.Fatalf("la principal %d sin primary_flag=1", r.ID)
			}
		} else if r.PrimaryFlag != nil {
			t.Fatalf("la no principal %d con primary_flag", r.ID)
		}
	}
	if len(found) != 1 {
		t.Fatalf("debía haber exactamente 1 principal, hay %d (%+v)", len(found), rows)
	}
	return found[0]
}

func newCustomer(t *testing.T, svc *ContactService, doc string, in ContactInput) *database.TenantContact {
	t.Helper()
	in.Type, in.DocType, in.DocNumber, in.BusinessName = "customer", "RUC", doc, "CLIENTE "+doc
	c, err := svc.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Escritor antiguo (apps/pantallas que mandan una sola dirección): crea y actualiza la principal; las demás no se tocan.
func TestContactAddresses_EscritorAntiguoSoloTocaLaPrincipal(t *testing.T) {
	db := setupAddressDB(t)
	svc := NewContactService(db)
	c := newCustomer(t, svc, "20100070970", ContactInput{Address: "Av. Uno 1", Ubigeo: "150101"})
	rows := addrs(t, db, c.ID)
	if len(rows) != 1 || !rows[0].IsPrimary || rows[0].Address != "Av. Uno 1" || rows[0].Label != "Principal" {
		t.Fatalf("alta antigua: %+v", rows)
	}
	if _, err := svc.AddAddress(c.ID, AddressInput{Label: "Almacén", Address: "Jr. Dos 2", Ubigeo: "150102"}); err != nil {
		t.Fatal(err)
	}
	// El cliente antiguo edita «su» dirección.
	if err := svc.Update(c.ID, ContactInput{Type: "customer", DocType: "RUC", DocNumber: "20100070970", BusinessName: "CLIENTE", Address: "Av. Uno 99", Ubigeo: "150101"}); err != nil {
		t.Fatal(err)
	}
	rows = addrs(t, db, c.ID)
	if len(rows) != 2 || onlyPrimary(t, rows).Address != "Av. Uno 99" || rows[1].Address != "Jr. Dos 2" {
		t.Fatalf("tras editar con escritor antiguo: %+v", rows)
	}
	if a, u, _ := mirror(t, db, c.ID); a != "Av. Uno 99" || u != "150101" {
		t.Fatalf("espejo: %q %q", a, u)
	}
	// Cliente nuevo sin dirección: no crea fila.
	d := newCustomer(t, svc, "20131312955", ContactInput{})
	if len(addrs(t, db, d.ID)) != 0 {
		t.Fatal("sin dirección no debía crear fila")
	}
}

// La lista completa reemplaza: edita las que traen id, crea las nuevas, elimina las que faltan, una sola principal y espejo.
func TestContactAddresses_ListaCompletaReemplazaYMarcaUnaPrincipal(t *testing.T) {
	db := setupAddressDB(t)
	svc := NewContactService(db)
	c := newCustomer(t, svc, "20100070970", ContactInput{Addresses: []AddressInput{
		{Label: "Casa", Address: "Casa 1", Ubigeo: "150101"},
		{Label: "Oficina", Address: "Oficina 2", Ubigeo: "150102", IsPrimary: true, Country: "pe"},
		{Address: "", Ubigeo: ""}, // fila en blanco: se ignora
		{Label: "Depósito", Address: "Depósito 3", Country: "us"},
	}})
	rows := addrs(t, db, c.ID)
	if len(rows) != 3 {
		t.Fatalf("esperaba 3 direcciones, hay %d", len(rows))
	}
	if p := onlyPrimary(t, rows); p.Address != "Oficina 2" || p.Country != "" {
		t.Fatalf("principal: %+v", p)
	}
	if a, u, _ := mirror(t, db, c.ID); a != "Oficina 2" || u != "150102" {
		t.Fatalf("espejo: %q %q", a, u)
	}
	if got, _ := svc.GetByID(c.ID); len(got.Addresses) != 3 || got.Addresses[0].Address != "Oficina 2" {
		t.Fatalf("GetByID debe traer la principal primero: %+v", got.Addresses)
	}

	// Segunda edición: la «Casa» pasa a principal y cambia, «Oficina» sale, «Depósito» sigue, entra «Nueva».
	if err := svc.Update(c.ID, ContactInput{Type: "customer", DocType: "RUC", DocNumber: "20100070970", BusinessName: "X", Addresses: []AddressInput{
		{ID: rows[0].ID, Label: "Casa", Address: "Casa 1 (nueva)", Ubigeo: "150101", IsPrimary: true},
		{ID: rows[2].ID, Label: "Depósito", Address: "Depósito 3", Country: "US"},
		{Label: "Nueva", Address: "Nueva 4", Ubigeo: "150103"},
	}}); err != nil {
		t.Fatal(err)
	}
	rows = addrs(t, db, c.ID)
	if len(rows) != 3 || onlyPrimary(t, rows).Address != "Casa 1 (nueva)" {
		t.Fatalf("tras reemplazar: %+v", rows)
	}
	for _, r := range rows {
		if r.Address == "Oficina 2" {
			t.Fatal("la dirección que no vino debía eliminarse")
		}
	}
	var withDeleted int64
	db.Unscoped().Model(&database.TenantContactAddress{}).Where("contact_id = ?", c.ID).Count(&withDeleted)
	if withDeleted != 4 {
		t.Fatalf("el borrado debe ser lógico: %d filas con eliminadas, esperaba 4", withDeleted)
	}
	// Sin ninguna marcada: la primera de la lista es la principal.
	if err := svc.Update(c.ID, ContactInput{Type: "customer", DocType: "RUC", DocNumber: "20100070970", BusinessName: "X", Addresses: []AddressInput{
		{Address: "A", Ubigeo: "150101"}, {Address: "B"},
	}}); err != nil {
		t.Fatal(err)
	}
	if p := onlyPrimary(t, addrs(t, db, c.ID)); p.Address != "A" {
		t.Fatalf("principal por defecto: %+v", p)
	}
	// Lista vacía no nil: sin direcciones y espejo vacío.
	if err := svc.Update(c.ID, ContactInput{Type: "customer", DocType: "RUC", DocNumber: "20100070970", BusinessName: "X", Addresses: []AddressInput{}}); err != nil {
		t.Fatal(err)
	}
	if len(addrs(t, db, c.ID)) != 0 {
		t.Fatal("lista vacía debía quitar todas")
	}
	if a, u, _ := mirror(t, db, c.ID); a != "" || u != "" {
		t.Fatalf("espejo debía vaciarse: %q %q", a, u)
	}
}

func TestContactAddresses_Validaciones(t *testing.T) {
	db := setupAddressDB(t)
	svc := NewContactService(db)
	c := newCustomer(t, svc, "20100070970", ContactInput{})
	bad := map[string]AddressInput{
		"ubigeo corto":     {Address: "X", Ubigeo: "1501"},
		"ubigeo no número": {Address: "X", Ubigeo: "15010A"},
		"etiqueta larga":   {Label: strings.Repeat("e", 61), Address: "X"},
		"dirección larga":  {Address: strings.Repeat("d", 256)},
		"vacía":            {Label: "solo etiqueta"},
	}
	for name, in := range bad {
		if _, err := svc.AddAddress(c.ID, in); err == nil {
			t.Errorf("%s: debía rechazarse", name)
		}
	}
	for i := 0; i < database.MaxContactAddresses; i++ {
		if _, err := svc.AddAddress(c.ID, AddressInput{Address: "Dir"}); err != nil {
			t.Fatalf("alta %d: %v", i+1, err)
		}
	}
	if _, err := svc.AddAddress(c.ID, AddressInput{Address: "una más"}); err == nil {
		t.Fatal("debía rechazar la dirección 21")
	}
	over := make([]AddressInput, database.MaxContactAddresses+1)
	for i := range over {
		over[i] = AddressInput{Address: "D"}
	}
	if err := svc.Update(c.ID, ContactInput{Type: "customer", DocType: "RUC", DocNumber: "20100070970", BusinessName: "X", Addresses: over}); err == nil {
		t.Fatal("la lista de 21 debía rechazarse")
	}
	if len(addrs(t, db, c.ID)) != database.MaxContactAddresses {
		t.Fatal("el rechazo no debe cambiar nada (transacción)")
	}
	// Una dirección de otro contacto no se puede editar por este contacto.
	other := newCustomer(t, svc, "20131312955", ContactInput{Address: "Ajena"})
	foreign := addrs(t, db, other.ID)[0]
	if _, err := svc.UpdateAddress(c.ID, foreign.ID, AddressInput{Address: "robada"}); err != ErrAddressNotFound {
		t.Fatalf("dirección ajena: %v", err)
	}
	if err := svc.DeleteAddress(c.ID, foreign.ID); err != ErrAddressNotFound {
		t.Fatalf("borrar ajena: %v", err)
	}
	if err := svc.Update(c.ID, ContactInput{Type: "customer", DocType: "RUC", DocNumber: "20100070970", BusinessName: "X",
		Addresses: []AddressInput{{ID: foreign.ID, Address: "robada"}}}); err != ErrAddressNotFound {
		t.Fatalf("id ajeno en la lista: %v", err)
	}
}

func TestContactAddresses_PrincipalSetDeleteYPromocion(t *testing.T) {
	db := setupAddressDB(t)
	svc := NewContactService(db)
	c := newCustomer(t, svc, "20100070970", ContactInput{})
	a1, _ := svc.AddAddress(c.ID, AddressInput{Address: "Uno", Ubigeo: "150101"})
	a2, _ := svc.AddAddress(c.ID, AddressInput{Address: "Dos", Ubigeo: "150102"})
	a3, _ := svc.AddAddress(c.ID, AddressInput{Address: "Tres", Ubigeo: "150103", IsPrimary: true})
	if onlyPrimary(t, addrs(t, db, c.ID)).ID != a3.ID {
		t.Fatalf("la tercera (marcada) debía ser principal")
	}
	if a, _, _ := mirror(t, db, c.ID); a != "Tres" {
		t.Fatalf("espejo %q", a)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(svc.SetPrimaryAddress(c.ID, a2.ID))
	if onlyPrimary(t, addrs(t, db, c.ID)).ID != a2.ID {
		t.Fatal("SetPrimary no cambió la principal")
	}
	// Se borra la principal: pasa a serlo la más antigua que queda.
	must(svc.DeleteAddress(c.ID, a2.ID))
	if p := onlyPrimary(t, addrs(t, db, c.ID)); p.ID != a1.ID {
		t.Fatalf("promoción: %+v", p)
	}
	if a, _, _ := mirror(t, db, c.ID); a != "Uno" {
		t.Fatalf("espejo tras promoción: %q", a)
	}
	// UpdateAddress marcando principal mueve la principal.
	if _, err := svc.UpdateAddress(c.ID, a3.ID, AddressInput{Address: "Tres b", Ubigeo: "150103", IsPrimary: true}); err != nil {
		t.Fatal(err)
	}
	if p := onlyPrimary(t, addrs(t, db, c.ID)); p.ID != a3.ID || p.Address != "Tres b" {
		t.Fatalf("update primaria: %+v", p)
	}
	must(svc.DeleteAddress(c.ID, a1.ID))
	must(svc.DeleteAddress(c.ID, a3.ID))
	if len(addrs(t, db, c.ID)) != 0 {
		t.Fatal("debían quedar 0")
	}
	if a, u, _ := mirror(t, db, c.ID); a != "" || u != "" {
		t.Fatalf("sin direcciones el espejo se vacía: %q %q", a, u)
	}
	// La BD misma impide dos principales aunque algo se salte el servicio.
	one := int8(1)
	must(db.Create(&database.TenantContactAddress{ContactID: c.ID, Address: "P1", IsPrimary: true, PrimaryFlag: &one}).Error)
	if err := db.Create(&database.TenantContactAddress{ContactID: c.ID, Address: "P2", IsPrimary: true, PrimaryFlag: &one}).Error; err == nil {
		t.Fatal("el índice único debía impedir una segunda principal")
	}
}

// Contacto con dirección en sus columnas pero sin filas (escritor antiguo o BD recién migrada): se ve como principal virtual.
func TestContactAddresses_PrincipalVirtualSiNoHayFilas(t *testing.T) {
	db := setupAddressDB(t)
	svc := NewContactService(db)
	c := database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "20100070970", BusinessName: "X", Address: "Solo espejo", Ubigeo: "150101", Active: true}
	db.Create(&c)
	got, err := svc.GetByID(c.ID)
	if err != nil || len(got.Addresses) != 1 || got.Addresses[0].ID != 0 || !got.Addresses[0].IsPrimary || got.Addresses[0].Address != "Solo espejo" {
		t.Fatalf("virtual: %+v %v", got.Addresses, err)
	}
}

// Importación de Excel: una dirección por fila → principal; reimportar actualiza solo la principal.
func TestContactAddresses_ImportacionExcel(t *testing.T) {
	db := setupAddressDB(t)
	svc := NewContactService(db)
	res, err := svc.BulkImportContacts([]BulkImportContactItem{{RowNumber: 2, DocType: "RUC", DocNumber: "20100070970", BusinessName: "CLI", Address: "Av. Excel 1", Ubigeo: "150101"}})
	if err != nil || res.Created != 1 {
		t.Fatalf("import: %+v", res)
	}
	var c database.TenantContact
	db.Where("doc_number = ?", "20100070970").First(&c)
	if _, err := svc.AddAddress(c.ID, AddressInput{Address: "Otra sucursal"}); err != nil {
		t.Fatal(err)
	}
	res, err = svc.BulkImportContacts([]BulkImportContactItem{{RowNumber: 2, DocType: "RUC", DocNumber: "20100070970", BusinessName: "CLI", Address: "Av. Excel 2", Ubigeo: "150101"}})
	if err != nil || res.Updated != 1 {
		t.Fatalf("reimport: %+v", res)
	}
	rows := addrs(t, db, c.ID)
	if len(rows) != 2 || onlyPrimary(t, rows).Address != "Av. Excel 2" || rows[1].Address != "Otra sucursal" {
		t.Fatalf("tras reimportar: %+v", rows)
	}
}

// Migración V202 sobre una BD con contactos previos: una principal por contacto con dirección, repetible, sin pisar ediciones.
func TestV202_BackfillRepetibleYSinPisarEdiciones(t *testing.T) {
	db := openAddressDB(t, false)
	db.Create(&database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "1", BusinessName: "A", Address: "  Av. A 1 ", Ubigeo: "150101", Active: true})
	db.Create(&database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "2", BusinessName: "B", Address: "", Ubigeo: "150102", Country: "US", Active: true})
	db.Create(&database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "3", BusinessName: "C", Active: true}) // sin dirección
	gone := database.TenantContact{Type: "customer", DocType: "RUC", DocNumber: "4", BusinessName: "D", Address: "Borrado", Active: true}
	db.Create(&gone)
	db.Delete(&gone)

	mig := tenantmigrations.V202ContactAddresses{}
	if err := mig.Up(db); err != nil {
		t.Fatal(err)
	}
	var rows []database.TenantContactAddress
	db.Order("contact_id").Find(&rows)
	if len(rows) != 3 {
		t.Fatalf("esperaba 3 principales (A, B y el borrado), hay %d: %+v", len(rows), rows)
	}
	if rows[0].Address != "Av. A 1" || !rows[0].IsPrimary || rows[0].PrimaryFlag == nil || rows[0].Label != "Principal" {
		t.Fatalf("A: %+v", rows[0])
	}
	if rows[1].Ubigeo != "150102" || rows[1].Country != "US" || rows[1].Address != "" {
		t.Fatalf("B: %+v", rows[1])
	}
	// Repetir no duplica ni pisa una edición hecha entre medias.
	db.Model(&database.TenantContactAddress{}).Where("id = ?", rows[0].ID).Update("address", "Editada")
	if err := mig.Up(db); err != nil {
		t.Fatal(err)
	}
	var n int64
	db.Model(&database.TenantContactAddress{}).Count(&n)
	var a database.TenantContactAddress
	db.First(&a, rows[0].ID)
	if n != 3 || a.Address != "Editada" {
		t.Fatalf("segunda corrida: %d filas, dirección %q", n, a.Address)
	}
	// El espejo de tenant_contacts no se tocó.
	var c database.TenantContact
	db.Where("doc_number = ?", "1").First(&c)
	if c.Address != "  Av. A 1 " {
		t.Fatalf("la migración no debía tocar tenant_contacts: %q", c.Address)
	}
	// Sin llave foránea hacia tenant_contacts (borrado de contactos es lógico; mismo esquema que en la flota).
	var fks int64
	if isSQLite(db) {
		var list []map[string]interface{}
		db.Raw("PRAGMA foreign_key_list(tenant_contact_addresses)").Scan(&list)
		fks = int64(len(list))
	} else {
		db.Raw("SELECT COUNT(*) FROM information_schema.table_constraints WHERE table_schema = DATABASE() AND table_name = 'tenant_contact_addresses' AND constraint_type = 'FOREIGN KEY'").Scan(&fks)
	}
	if fks != 0 {
		t.Fatalf("no debía haber llaves foráneas: %d", fks)
	}
}

// Un ubigeo que no está en el catálogo se rechaza al guardar la dirección (si no, abortaría la emisión del comprobante); con el
// catálogo sin cargar no se puede afirmar nada y se acepta.
func TestAddress_UbigeoDebeExistirEnElCatalogo(t *testing.T) {
	db := setupContactImportAddrDB(t)
	if err := db.AutoMigrate(&database.UbiDistrito{}); err != nil {
		t.Fatal(err)
	}
	svc := NewContactService(db)
	c := database.TenantContact{Type: "customer", DocType: "1", DocNumber: "45678912", BusinessName: "X", Active: true}
	if err := db.Create(&c).Error; err != nil {
		t.Fatal(err)
	}
	// Catálogo vacío: se acepta.
	if _, err := svc.AddAddress(c.ID, AddressInput{Address: "Calle 1", Ubigeo: "999999"}); err != nil {
		t.Fatalf("sin catálogo debía aceptar: %v", err)
	}
	db.Create(&database.UbiDistrito{ID: "150101", Nombre: "Lima", ProvinciaID: "1501", RegionID: "15"})
	if _, err := svc.AddAddress(c.ID, AddressInput{Address: "Calle 2", Ubigeo: "150101"}); err != nil {
		t.Fatalf("ubigeo existente debía aceptarse: %v", err)
	}
	if _, err := svc.AddAddress(c.ID, AddressInput{Address: "Calle 3", Ubigeo: "123456"}); err == nil {
		t.Fatal("ubigeo inexistente debía rechazarse")
	}
}
