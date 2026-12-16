package service

import (
	"log"
	"time"

	salesvc "tukifac/internal/sales/service"
	"tukifac/pkg/database"
	"tukifac/pkg/tax"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// POSCheckoutInput reúne, en una sola operación, todo lo que hoy el POS de venta
// rápida envía en 4 requests (openSession → addOrder → getSession → billSession).
type POSCheckoutInput struct {
	// Sesión: si SessionID viene (borrador POS existente) se reutiliza; si no, se abre una nueva.
	SessionID         *uint
	BranchID          uint
	UserID            uint
	EmployeeType      string
	StaffID           *uint
	OrderType         string
	Guests            int
	Notes             string
	ContactID         *uint
	ContactAddressID  *uint // dirección del cliente elegida para el comprobante (nil = la principal)
	CustomerName      string
	CustomerPhone     string
	DeliveryDriverID  *uint
	DeliveryAddress   string
	DeliveryReference string
	EstimatedMinutes  int

	// Pedido (ítems del carrito).
	Items []NewOrderItem

	// Cobro.
	SeriesID       uint
	DocType        string
	Currency       string
	IssueDate      time.Time
	CashSessionID  *uint
	DiscountMode   string
	DiscountValue  float64
	DiscountAmount float64
	// ApplyServiceCharge cobra el recargo al consumo de la empresa (% de la configuración, calculado en servidor).
	ApplyServiceCharge bool
	Payments           []PaymentInput
	CentralTenantID    uint
	// IdempotencyKey: UUID por intento de cobro; un reintento devuelve la venta ya creada.
	IdempotencyKey string
	// FiscalObservations: texto adicional del comprobante.
	FiscalObservations string
	// PrintConsumptionLabel: venta «por consumo»; vacío = detallada.
	PrintConsumptionLabel string
}

// RestaurantPOSCheckoutService orquesta el checkout del POS de venta rápida
// reutilizando de forma SECUENCIAL los servicios existentes (Opción A): no hay
// refactorización transaccional profunda; cada paso conserva su propia transacción
// y bloqueo, igual que hoy. El beneficio es eliminar los round-trips HTTP: el
// cliente hace una sola llamada y el backend encadena los pasos sin latencia de red
// entre ellos.
//
// No modifica el flujo de mesas/comandas/cocina: solo compone Open+Add+Bill para el POS.
// La venta rápida SIEMPRE cierra la sesión (CloseSession=true) y NO imprime a cocina
// (mismo comportamiento que el flujo actual del POS).
type RestaurantPOSCheckoutService struct {
	rs *RestaurantService
}

// NewRestaurantPOSCheckoutService construye el orquestador sobre el servicio base.
func NewRestaurantPOSCheckoutService(db *gorm.DB) *RestaurantPOSCheckoutService {
	return &RestaurantPOSCheckoutService{rs: New(db)}
}

// Checkout ejecuta OpenSession → AddOrder → BillTable y devuelve la venta creada.
// La construcción de print_data y el encolado fiscal se hacen en el handler (igual
// que en BillSession), para mantener este servicio enfocado en el dominio del POS.
func (s *RestaurantPOSCheckoutService) Checkout(in POSCheckoutInput, taxCfg tax.Config) (*database.TenantSale, error) {
	// Venta directa: sin mesa ni cocina, así que no hay nada que gestionar. Se emite con el
	// mismo servicio que el panel ERP, en una sola transacción, en vez de crear sesión +
	// pedido + comandas para borrarlas al facturar.
	if isDirectSaleCheckout(in) {
		return s.checkoutDirect(in, taxCfg)
	}

	// Reintento de un cobro ya guardado: devolver la venta ANTES de abrir otra sesión y pedido
	// (takeaway/delivery crean sesión nueva en cada llamada, así que sin esto un reintento
	// dejaría pedidos huérfanos además de la venta duplicada).
	in.IdempotencyKey = salesvc.NormalizeIdempotencyKey(in.IdempotencyKey)
	if existing, err := salesvc.FindSaleByIdempotencyKey(s.rs.db, in.UserID, in.IdempotencyKey); err != nil {
		return nil, err
	} else if existing != nil {
		return existing, salesvc.ErrIdempotentReplay
	}

	// 1) Sesión: reutilizar la existente o abrir una nueva (venta rápida sin mesa).
	var sessionID uint
	// Una sesión creada por este mismo cobro se deshace si no se llega a cobrar: si no, quedaban comandas en cocina que nadie
	// cobraría y que además retenían stock.
	createdHere := false
	discard := func() {
		if createdHere {
			if err := s.rs.discardUnbilledSession(sessionID); err != nil {
				log.Printf("[restaurant] no se pudo descartar el pedido %d tras un cobro fallido: %v", sessionID, err)
			}
		}
	}
	if in.SessionID != nil && *in.SessionID > 0 {
		sessionID = *in.SessionID
	} else {
		guests := in.Guests
		if guests <= 0 {
			guests = 1
		}
		sess, err := s.rs.OpenSession(OpenSessionInput{
			TableID:           nil,
			StaffID:           in.StaffID,
			BranchID:          in.BranchID,
			UserID:            in.UserID,
			Guests:            guests,
			Notes:             in.Notes,
			OrderType:         in.OrderType,
			ContactID:         in.ContactID,
			CustomerName:      in.CustomerName,
			CustomerPhone:     in.CustomerPhone,
			DeliveryDriverID:  in.DeliveryDriverID,
			DeliveryAddress:   in.DeliveryAddress,
			DeliveryReference: in.DeliveryReference,
			EstimatedMinutes:  in.EstimatedMinutes,
		})
		if err != nil {
			return nil, err
		}
		sessionID = sess.ID
		createdHere = true
	}

	// 2) Pedido: agregar los ítems del carrito (crea comandas, igual que hoy).
	if len(in.Items) > 0 {
		if _, err := s.rs.AddOrder(sessionID, in.StaffID, in.UserID, in.Items, in.Notes); err != nil {
			discard()
			return nil, err
		}
	}

	// 3) Cobro: factura la sesión y la cierra (borra las comandas, sin cocina).
	sale, err := s.rs.BillTable(BillInput{
		SessionID:          sessionID,
		UserID:             in.UserID,
		EmployeeType:       in.EmployeeType,
		SeriesID:           in.SeriesID,
		DocType:            in.DocType,
		IssueDate:          in.IssueDate,
		Currency:           in.Currency,
		ContactID:          in.ContactID,
		ContactAddressID:   in.ContactAddressID,
		Payments:           in.Payments,
		CashSessionID:      in.CashSessionID,
		CloseSession:       true,
		DiscountAmount:     in.DiscountAmount,
		DiscountMode:       in.DiscountMode,
		DiscountValue:      in.DiscountValue,
		ApplyServiceCharge: in.ApplyServiceCharge,
		CentralTenantID:    in.CentralTenantID,
		IdempotencyKey:     in.IdempotencyKey,
		FiscalObservations: in.FiscalObservations,
		PrintConsumptionLabel: in.PrintConsumptionLabel,
	}, taxCfg)
	if err != nil {
		discard() // no hace nada si el pedido sí llegó a cobrarse
	}
	return sale, err
}

// discardUnbilledSession borra un pedido que sigue abierto y sin ningún cobro.
func (s *RestaurantService) discardUnbilledSession(sessionID uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var sess database.TenantTableSession
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&sess, sessionID).Error; err != nil {
			return err
		}
		if sess.Status != sessionStatusOpen || sess.SaleID != nil {
			return nil
		}
		var billed int64
		if err := tx.Model(&database.TenantComanda{}).Where("session_id = ? AND billed_at IS NOT NULL", sessionID).Count(&billed).Error; err != nil {
			return err
		}
		if billed > 0 {
			return nil
		}
		if err := tx.Where("session_id = ?", sessionID).Delete(&database.TenantComanda{}).Error; err != nil {
			return err
		}
		if err := tx.Where("session_id = ?", sessionID).Delete(&database.TenantTableOrder{}).Error; err != nil {
			return err
		}
		if err := tx.Delete(&database.TenantTableSession{}, sessionID).Error; err != nil {
			return err
		}
		if sess.TableID != nil {
			return s.syncTableStatusFromOpenSession(tx, *sess.TableID)
		}
		return nil
	})
}
