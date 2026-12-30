package service

import (
	"errors"
	"log"
	"strings"
	"time"

	"tukifac/pkg/database"

	"gorm.io/gorm"
)

var (
	ErrProspectNotFound = errors.New("prospecto no encontrado")
	// ErrProspectState la acción no corresponde al estado actual (ya activado, descartado…).
	ErrProspectState = errors.New("el prospecto no admite esta acción")
)

// activationTimeout: pasado este tiempo una activación a medias (p. ej. el servidor se
// reinició) se puede volver a intentar.
const activationTimeout = 15 * time.Minute

var (
	prospectPaymentStatuses = map[string]bool{"pending": true, "received": true, "deposit": true, "free": true}
	prospectFormStatuses    = map[string]bool{"pending": true, "received": true, "no_response": true}
	prospectRubros          = map[string]bool{"general": true, "gastronomico": true}
	prospectMonths          = map[int]bool{0: true, 1: true, 3: true, 6: true, 12: true}
)

// ProspectInput campos que se editan de un prospecto.
type ProspectInput struct {
	RegisteredOn  string  `json:"registered_on"`
	SellerName    string  `json:"seller_name"`
	BusinessName  string  `json:"business_name"`
	Document      string  `json:"document"`
	Phone         string  `json:"phone"`
	Rubro         string  `json:"rubro"`
	PlanID        uint    `json:"plan_id"`
	Months        int     `json:"months"`
	Notes         string  `json:"notes"`
	PaymentStatus string  `json:"payment_status"`
	DepositAmount float64 `json:"deposit_amount"`
	FormStatus    string  `json:"form_status"`
}

// ProspectActor quién hace la acción. Solo un administrador puede cambiar el vendedor.
type ProspectActor struct {
	ID    uint
	Email string
	Admin bool
}

type ProspectListParams struct {
	Status  string // pending | activated | discarded | "" (todos)
	Query   string
	Seller  string
	Page    int
	PerPage int
}

type ProspectService struct {
	db      *gorm.DB
	tenants *TenantService
	// createTenant crea la empresa real; es un campo para poder probar la activación sin MySQL.
	createTenant func(CreateTenantInput) (*database.Tenant, error)
}

func NewProspectService() *ProspectService {
	tenants := NewTenantService()
	return &ProspectService{db: tenants.db, tenants: tenants, createTenant: tenants.Create}
}

func (s *ProspectService) actorName(actor ProspectActor) string {
	var u database.SuperAdminUser
	if err := s.db.Select("name").Where("id = ?", actor.ID).First(&u).Error; err == nil {
		if name := strings.TrimSpace(u.Name); name != "" {
			return truncateRunes(name, 80)
		}
	}
	return truncateRunes(actor.Email, 80)
}

func truncateRunes(v string, max int) string {
	r := []rune(v)
	if len(r) > max {
		return string(r[:max])
	}
	return v
}

// clean valida la entrada y la vuelca sobre p (sin tocar el vendedor).
func (s *ProspectService) clean(p *database.SaasProspect, in ProspectInput) error {
	var err error
	for _, f := range []struct {
		dst        *string
		label, val string
		max        int
	}{
		{&p.BusinessName, "Empresa", in.BusinessName, 255},
		{&p.Document, "RUC / DNI", in.Document, 20},
		{&p.Phone, "Celular", in.Phone, 30},
		{&p.Notes, "Observaciones", in.Notes, 1000},
	} {
		if *f.dst, err = cleanText(f.label, f.val, f.max); err != nil {
			return err
		}
	}
	if p.BusinessName == "" {
		return inputErr("falta la empresa o razón social")
	}
	if p.Phone == "" {
		return inputErr("falta el número de celular")
	}
	if p.Rubro = strings.TrimSpace(in.Rubro); !prospectRubros[p.Rubro] {
		return inputErr("elige el rubro")
	}
	if p.PaymentStatus = strings.TrimSpace(in.PaymentStatus); p.PaymentStatus == "" {
		p.PaymentStatus = "pending"
	}
	if !prospectPaymentStatuses[p.PaymentStatus] {
		return inputErr("estado de pago desconocido")
	}
	if p.FormStatus = strings.TrimSpace(in.FormStatus); p.FormStatus == "" {
		p.FormStatus = "pending"
	}
	if !prospectFormStatuses[p.FormStatus] {
		return inputErr("estado del formulario desconocido")
	}
	p.DepositAmount = 0
	if p.PaymentStatus == "deposit" {
		if in.DepositAmount < 0 || in.DepositAmount > 1_000_000 {
			return inputErr("monto del adelanto no válido")
		}
		p.DepositAmount = in.DepositAmount
	}
	if !prospectMonths[in.Months] {
		return inputErr("ciclo no válido")
	}
	p.Months = in.Months
	if in.PlanID == 0 {
		p.PlanID, p.PlanName = 0, ""
	} else if in.PlanID != p.PlanID {
		var plan database.SaasPlan
		if err := s.db.Where("id = ?", in.PlanID).First(&plan).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return inputErr("el plan elegido no existe")
			}
			return err
		}
		p.PlanID, p.PlanName = plan.ID, plan.Name
	}
	date, err := cleanDate("Fecha de registro", in.RegisteredOn)
	if err != nil {
		return err
	}
	if date != "" {
		p.RegisteredOn = date
	}
	return nil
}

func (s *ProspectService) Get(id uint) (database.SaasProspect, error) {
	var p database.SaasProspect
	if err := s.db.Where("id = ?", id).First(&p).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return p, ErrProspectNotFound
		}
		return p, err
	}
	return p, nil
}

func (s *ProspectService) Create(in ProspectInput, actor ProspectActor) (database.SaasProspect, error) {
	p := database.SaasProspect{
		Status:       database.ProspectPending,
		RegisteredOn: time.Now().Format("2006-01-02"),
		CreatedByID:  actor.ID,
	}
	if err := s.clean(&p, in); err != nil {
		return p, err
	}
	seller, err := cleanText("Vendedor", in.SellerName, 80)
	if err != nil {
		return p, err
	}
	if !actor.Admin || seller == "" {
		seller = s.actorName(actor)
	}
	p.SellerName = seller
	return p, s.db.Create(&p).Error
}

// Update edita un prospecto pendiente. Activado o descartado queda como historial.
func (s *ProspectService) Update(id uint, in ProspectInput, actor ProspectActor) (database.SaasProspect, error) {
	p, err := s.Get(id)
	if err != nil {
		return p, err
	}
	if p.Status != database.ProspectPending {
		return p, ErrProspectState
	}
	if err := s.clean(&p, in); err != nil {
		return p, err
	}
	if actor.Admin {
		seller, err := cleanText("Vendedor", in.SellerName, 80)
		if err != nil {
			return p, err
		}
		if seller != "" {
			p.SellerName = seller
		}
	}
	// Condicionado al estado: si alguien lo activó mientras tanto, no se pisa el historial.
	res := s.db.Model(&p).Where("status = ?", database.ProspectPending).Select("*").
		Omit("id", "created_at", "status", "tenant_id").Updates(&p)
	if res.Error != nil {
		return p, res.Error
	}
	if res.RowsAffected == 0 {
		return p, ErrProspectState
	}
	return p, nil
}

func (s *ProspectService) transition(id uint, from string, values map[string]any) error {
	if _, err := s.Get(id); err != nil {
		return err
	}
	res := s.db.Model(&database.SaasProspect{}).Where("id = ? AND status = ?", id, from).Updates(values)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrProspectState
	}
	return nil
}

func (s *ProspectService) Discard(id uint, reason string) error {
	reason, err := cleanText("Motivo", reason, 255)
	if err != nil {
		return err
	}
	if reason == "" {
		return inputErr("indica por qué se descarta")
	}
	return s.transition(id, database.ProspectPending,
		map[string]any{"status": database.ProspectDiscarded, "discard_reason": reason})
}

func (s *ProspectService) Restore(id uint) error {
	return s.transition(id, database.ProspectDiscarded,
		map[string]any{"status": database.ProspectPending, "discard_reason": ""})
}

// ActivateInput datos para crear la empresa. Pueden diferir de lo anotado en el prospecto,
// que no se modifica.
type ActivateInput struct {
	Tenant       CreateTenantInput `json:"tenant"`
	Channel      string            `json:"channel"`
	ContactName  string            `json:"contact_name"`
	ContactPhone string            `json:"contact_phone"`
}

// Activate crea la empresa del prospecto y lo marca como activado.
func (s *ProspectService) Activate(id uint, in ActivateInput, actor ProspectActor) (*database.Tenant, error) {
	p, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	// Antes de crear nada: la ficha no puede fallar por largo cuando la empresa ya existe.
	for _, f := range []struct {
		dst   *string
		label string
		max   int
	}{{&in.Channel, "Canal", 40}, {&in.ContactName, "Contacto", 120}, {&in.ContactPhone, "Celular de contacto", 30}} {
		if *f.dst, err = cleanText(f.label, *f.dst, f.max); err != nil {
			return nil, err
		}
	}

	claim := s.db.Model(&database.SaasProspect{}).
		Where("id = ? AND (status = ? OR (status = ? AND updated_at < ?))",
			id, database.ProspectPending, database.ProspectActivating, time.Now().Add(-activationTimeout)).
		Updates(map[string]any{"status": database.ProspectActivating})
	if claim.Error != nil {
		return nil, claim.Error
	}
	if claim.RowsAffected == 0 {
		return nil, ErrProspectState
	}

	done := false
	defer func() {
		if done {
			return
		}
		if err := s.db.Model(&database.SaasProspect{}).Where("id = ? AND status = ?", id, database.ProspectActivating).
			Updates(map[string]any{"status": database.ProspectPending}).Error; err != nil {
			log.Printf("[prospects] prospecto %d quedó en 'activating': %v", id, err)
		}
	}()

	tenant, err := s.createTenant(in.Tenant)
	if err != nil {
		return nil, err
	}
	done = true

	// La empresa ya existe: lo que sigue se registra pero no deshace el alta.
	if err := s.db.Model(&database.SaasProspect{}).Where("id = ?", id).Updates(map[string]any{
		"status": database.ProspectActivated, "tenant_id": tenant.ID,
		"activated_at": time.Now(), "activated_by": actor.Email,
	}).Error; err != nil {
		log.Printf("[prospects] empresa %d creada pero el prospecto %d no se marcó activado: %v", tenant.ID, id, err)
	}
	contactPhone := in.ContactPhone
	if contactPhone == "" {
		contactPhone = p.Phone
	}
	if _, err := s.tenants.SaveProfile(tenant.ID, TenantProfileInput{
		Seller: p.SellerName, Channel: in.Channel, ContactName: in.ContactName, ContactPhone: contactPhone,
		FormReceived:    p.FormStatus == "received",
		DepositReceived: p.PaymentStatus == "received" || p.PaymentStatus == "deposit",
	}); err != nil {
		log.Printf("[prospects] no se guardó la ficha de la empresa %d: %v", tenant.ID, err)
	}
	return tenant, nil
}

// List devuelve los prospectos (los más recientes primero) y cuántos hay en cada estado.
func (s *ProspectService) List(params ProspectListParams) ([]database.SaasProspect, int64, map[string]int64, error) {
	rows := []database.SaasProspect{}
	counts := map[string]int64{database.ProspectPending: 0, database.ProspectActivated: 0, database.ProspectDiscarded: 0}

	var grouped []struct {
		Status string
		N      int64
	}
	if err := s.db.Model(&database.SaasProspect{}).Select("status, COUNT(*) AS n").Group("status").
		Scan(&grouped).Error; err != nil {
		return nil, 0, nil, err
	}
	for _, g := range grouped {
		status := g.Status
		if status == database.ProspectActivating {
			status = database.ProspectPending
		}
		counts[status] += g.N
	}

	q := s.db.Model(&database.SaasProspect{})
	switch params.Status {
	case database.ProspectPending:
		q = q.Where("status IN ?", []string{database.ProspectPending, database.ProspectActivating})
	case database.ProspectActivated, database.ProspectDiscarded:
		q = q.Where("status = ?", params.Status)
	}
	if term := strings.TrimSpace(params.Query); term != "" {
		like := "%" + term + "%"
		q = q.Where("business_name LIKE ? OR document LIKE ? OR phone LIKE ?", like, like, like)
	}
	if params.Seller != "" {
		q = q.Where("seller_name = ?", params.Seller)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, nil, err
	}
	err := q.Order("registered_on DESC, id DESC").
		Limit(params.PerPage).Offset((params.Page - 1) * params.PerPage).Find(&rows).Error
	return rows, total, counts, err
}

// Sellers vendedores que ya tienen prospectos (para filtrar).
func (s *ProspectService) Sellers() ([]string, error) {
	out := []string{}
	err := s.db.Model(&database.SaasProspect{}).Distinct("seller_name").Where("seller_name <> ''").
		Order("seller_name").Pluck("seller_name", &out).Error
	return out, err
}

// ProspectPlan lo mínimo del catálogo para anotar un contrato sin permiso sobre Planes.
type ProspectPlan struct {
	ID   uint   `json:"id"`
	Name string `json:"name"`
}

func (s *ProspectService) Plans() ([]ProspectPlan, error) {
	out := []ProspectPlan{}
	err := s.db.Model(&database.SaasPlan{}).Select("id, name").Where("active = ?", true).
		Order("price, name").Scan(&out).Error
	return out, err
}

type ProspectDuplicate struct {
	Kind string `json:"kind"` // prospect | tenant
	Name string `json:"name"`
}

// Duplicates prospectos o empresas que ya usan ese documento o celular (solo aviso).
func (s *ProspectService) Duplicates(document, phone string, excludeID uint) ([]ProspectDuplicate, error) {
	out := []ProspectDuplicate{}
	document, phone = strings.TrimSpace(document), strings.TrimSpace(phone)
	// Un celular a medio escribir no identifica a nadie.
	if len(phone) < 6 {
		phone = ""
	}
	if document == "" && phone == "" {
		return out, nil
	}
	var names []string
	if err := s.db.Model(&database.SaasProspect{}).
		Where("id <> ? AND status <> ?", excludeID, database.ProspectActivated).
		Where("(document <> '' AND document = ?) OR (phone <> '' AND phone = ?)", document, phone).
		Limit(5).Pluck("business_name", &names).Error; err != nil {
		return nil, err
	}
	for _, n := range names {
		out = append(out, ProspectDuplicate{Kind: "prospect", Name: n})
	}
	names = nil
	if err := s.db.Model(&database.Tenant{}).Joins(tenantProfileJoin).
		Where("(tenants.ruc <> '' AND tenants.ruc = ?) OR (tenants.phone <> '' AND tenants.phone = ?) OR (tp.contact_phone <> '' AND tp.contact_phone = ?)",
			document, phone, phone).
		Limit(5).Pluck("tenants.name", &names).Error; err != nil {
		return nil, err
	}
	for _, n := range names {
		out = append(out, ProspectDuplicate{Kind: "tenant", Name: n})
	}
	return out, nil
}

// TenantsByIDs empresas creadas a partir de prospectos (para mostrar lo que se activó).
func (s *ProspectService) TenantsByIDs(ids []uint) ([]database.Tenant, error) {
	out := []database.Tenant{}
	if len(ids) == 0 {
		return out, nil
	}
	err := s.db.Where("id IN ?", ids).Find(&out).Error
	return out, err
}

func (s *ProspectService) PlanNames(tenants []database.Tenant) (map[uint]string, error) {
	ids := make([]uint, 0, len(tenants))
	names := make(map[uint]string, len(tenants))
	for _, t := range tenants {
		ids = append(ids, t.ID)
		names[t.ID] = t.Plan
	}
	refs, err := s.tenants.PlanRefsByTenantIDs(ids, names)
	if err != nil {
		return nil, err
	}
	out := make(map[uint]string, len(tenants))
	for _, t := range tenants {
		if ref, ok := refs[t.ID]; ok && ref.PlanName != "" {
			out[t.ID] = ref.PlanName
		} else {
			out[t.ID] = t.Plan
		}
	}
	return out, nil
}
