package service

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"tukifac/pkg/database"

	"gorm.io/gorm"
)

var (
	ErrProfileTenantNotFound = errors.New("empresa no encontrada")
	// ErrProfileInput marca los errores de validación (se responden como 400).
	ErrProfileInput = errors.New("dato inválido")
)

var profileEntryTypes = map[string]bool{"": true, "paid": true, "free_1": true, "free_3": true, "free_6": true}

// TenantProfileInput campos editables de la ficha comercial.
type TenantProfileInput struct {
	Seller       string `json:"seller"`
	Channel      string `json:"channel"`
	ContactName  string `json:"contact_name"`
	ContactPhone string `json:"contact_phone"`
	StartDate    string `json:"start_date"`
	EntryType    string `json:"entry_type"`
	ChurnDate    string `json:"churn_date"`
	ChurnReason  string `json:"churn_reason"`

	FormReceived     bool   `json:"form_received"`
	DepositReceived  bool   `json:"deposit_received"`
	WhatsappGroup    bool   `json:"whatsapp_group"`
	PrinterDelivered bool   `json:"printer_delivered"`
	PrinterModel     string `json:"printer_model"`
	TrainingStatus   string `json:"training_status"`
	TrainingAt       string `json:"training_at"`
	Trainer          string `json:"trainer"`
	RecordingSent    bool   `json:"recording_sent"`

	TaxRegime   string `json:"tax_regime"`
	Certificate string `json:"certificate"`
	JungleZone  bool   `json:"jungle_zone"`
}

var (
	profileTaxRegimes   = map[string]bool{"": true, "nrus": true, "rer": true, "mype": true, "general": true}
	profileCertificates = map[string]bool{"": true, "demo": true, "sunat": true, "pse": true}
)

var profileTrainingStatuses = map[string]bool{"": true, "scheduled": true, "done": true, "no_show": true}

func inputErr(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrProfileInput, fmt.Sprintf(format, a...))
}

// cleanText recorta espacios y valida el largo contra la columna (MySQL estricto rechazaría
// el guardado y uno no estricto lo truncaría en silencio).
func cleanText(label, v string, max int) (string, error) {
	v = strings.TrimSpace(v)
	if utf8.RuneCountInString(v) > max {
		return "", inputErr("%s admite hasta %d caracteres", label, max)
	}
	return v, nil
}

func cleanDate(label, v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	if _, err := time.Parse("2006-01-02", v); err != nil {
		return "", inputErr("%s no es una fecha válida", label)
	}
	return v, nil
}

func (s *TenantService) requireTenant(tenantID uint) error {
	var n int64
	if err := s.db.Model(&database.Tenant{}).Where("id = ?", tenantID).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return ErrProfileTenantNotFound
	}
	return nil
}

// GetProfile devuelve la ficha (vacía si aún no se guardó) y la bitácora, lo más reciente primero.
func (s *TenantService) GetProfile(tenantID uint) (database.SaasTenantProfile, []database.SaasTenantNote, error) {
	profile := database.SaasTenantProfile{TenantID: tenantID}
	notes := []database.SaasTenantNote{}
	if err := s.requireTenant(tenantID); err != nil {
		return profile, notes, err
	}
	if err := s.db.Where("tenant_id = ?", tenantID).First(&profile).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return profile, notes, err
	}
	err := s.db.Where("tenant_id = ?", tenantID).Order("created_at desc, id desc").Limit(200).Find(&notes).Error
	return profile, notes, err
}

// SaveProfile crea o reemplaza la ficha comercial.
func (s *TenantService) SaveProfile(tenantID uint, in TenantProfileInput) (database.SaasTenantProfile, error) {
	p := database.SaasTenantProfile{
		TenantID: tenantID, EntryType: strings.TrimSpace(in.EntryType), TrainingStatus: strings.TrimSpace(in.TrainingStatus),
		FormReceived: in.FormReceived, DepositReceived: in.DepositReceived, WhatsappGroup: in.WhatsappGroup,
		PrinterDelivered: in.PrinterDelivered, RecordingSent: in.RecordingSent,
		TaxRegime: strings.TrimSpace(in.TaxRegime), Certificate: strings.TrimSpace(in.Certificate), JungleZone: in.JungleZone,
	}
	if err := s.requireTenant(tenantID); err != nil {
		return p, err
	}
	if !profileEntryTypes[p.EntryType] {
		return p, inputErr("forma de ingreso desconocida")
	}
	if !profileTaxRegimes[p.TaxRegime] {
		return p, inputErr("régimen desconocido")
	}
	if !profileCertificates[p.Certificate] {
		return p, inputErr("certificado desconocido")
	}
	if !profileTrainingStatuses[p.TrainingStatus] {
		return p, inputErr("estado de capacitación desconocido")
	}
	if p.TrainingAt = strings.TrimSpace(in.TrainingAt); p.TrainingAt != "" {
		if _, err := time.Parse("2006-01-02T15:04", p.TrainingAt); err != nil {
			return p, inputErr("Fecha de capacitación no es válida")
		}
	}
	var err error
	for _, f := range []struct {
		dst        *string
		label, val string
		max        int
	}{
		{&p.Seller, "Vendedor", in.Seller, 80},
		{&p.Channel, "Canal", in.Channel, 40},
		{&p.ContactName, "Contacto", in.ContactName, 120},
		{&p.ContactPhone, "Celular", in.ContactPhone, 30},
		{&p.ChurnReason, "Motivo de baja", in.ChurnReason, 255},
		{&p.PrinterModel, "Modelo de ticketera", in.PrinterModel, 80},
		{&p.Trainer, "Capacitador", in.Trainer, 80},
	} {
		if *f.dst, err = cleanText(f.label, f.val, f.max); err != nil {
			return p, err
		}
	}
	if p.StartDate, err = cleanDate("Fecha de inicio", in.StartDate); err != nil {
		return p, err
	}
	if p.ChurnDate, err = cleanDate("Fecha de baja", in.ChurnDate); err != nil {
		return p, err
	}
	var prev database.SaasTenantProfile
	switch err := s.db.Where("tenant_id = ?", tenantID).First(&prev).Error; {
	case err == nil:
		p.CreatedAt = prev.CreatedAt
		return p, s.db.Save(&p).Error
	case errors.Is(err, gorm.ErrRecordNotFound):
		return p, s.db.Create(&p).Error
	default:
		return p, err
	}
}

// AddNote agrega una anotación a la bitácora.
func (s *TenantService) AddNote(tenantID, authorID uint, authorEmail, note, nextContact, noticeFor string) (database.SaasTenantNote, error) {
	n := database.SaasTenantNote{TenantID: tenantID, AuthorID: authorID, AuthorEmail: authorEmail}
	if err := s.requireTenant(tenantID); err != nil {
		return n, err
	}
	var err error
	if n.Note, err = cleanText("La nota", note, 2000); err != nil {
		return n, err
	}
	if n.Note == "" {
		return n, inputErr("la nota está vacía")
	}
	if n.NextContact, err = cleanDate("Próximo contacto", nextContact); err != nil {
		return n, err
	}
	if n.NoticeFor, err = cleanDate("Vencimiento avisado", noticeFor); err != nil {
		return n, err
	}
	return n, s.db.Create(&n).Error
}

// LastNoticesByTenantIDs último aviso de vencimiento registrado por empresa.
func (s *TenantService) LastNoticesByTenantIDs(ids []uint) (map[uint]database.SaasTenantNote, error) {
	out := make(map[uint]database.SaasTenantNote, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var rows []database.SaasTenantNote
	if err := s.db.Where("tenant_id IN ? AND notice_for <> ''", ids).Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.TenantID] = r
	}
	return out, nil
}

// ProfileOptions valores ya usados de vendedor y canal (para filtrar y autocompletar).
func (s *TenantService) ProfileOptions() (sellers, channels []string, err error) {
	sellers, channels = []string{}, []string{}
	for column, dst := range map[string]*[]string{"seller": &sellers, "channel": &channels} {
		if err = s.db.Model(&database.SaasTenantProfile{}).Distinct(column).Where(column+" <> ''").
			Order(column).Pluck(column, dst).Error; err != nil {
			return nil, nil, err
		}
	}
	return sellers, channels, nil
}

// ProfilesByTenantIDs fichas de las empresas de una página del listado.
func (s *TenantService) ProfilesByTenantIDs(ids []uint) (map[uint]database.SaasTenantProfile, error) {
	out := make(map[uint]database.SaasTenantProfile, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var rows []database.SaasTenantProfile
	if err := s.db.Where("tenant_id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.TenantID] = r
	}
	return out, nil
}

// hasEmittedSQL: la empresa ya tiene algún comprobante electrónico registrado en la central
// (consumo de cupo o resumen fiscal diario).
const hasEmittedSQL = `(EXISTS (SELECT 1 FROM saas_electronic_document_usages u WHERE u.tenant_id = tenants.id)
	OR EXISTS (SELECT 1 FROM tenant_fiscal_daily d WHERE d.tenant_id = tenants.id AND d.cnt > 0))`

// EmittedTenantIDs cuáles de estas empresas ya emitieron.
func (s *TenantService) EmittedTenantIDs(ids []uint) (map[uint]bool, error) {
	out := make(map[uint]bool, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var found []uint
	if err := s.db.Model(&database.Tenant{}).Where("tenants.id IN ?", ids).Where(hasEmittedSQL).
		Pluck("tenants.id", &found).Error; err != nil {
		return nil, err
	}
	for _, id := range found {
		out[id] = true
	}
	return out, nil
}
