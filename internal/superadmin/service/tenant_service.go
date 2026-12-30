package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"tukifac/pkg/branchscope"

	"tukifac/config"
	authsvc "tukifac/internal/auth/service"
	restaurantsvc "tukifac/internal/restaurant/service"
	usersvc "tukifac/internal/users/service"
	"tukifac/pkg/database"
	"tukifac/pkg/database/engine"
	"tukifac/pkg/database/tenantbackfills"
	"tukifac/pkg/domains"
	"tukifac/pkg/mastercode"
	"tukifac/pkg/middleware"
	"tukifac/pkg/pagination"
	"tukifac/pkg/saas"
	"tukifac/pkg/taxregime"
	"tukifac/pkg/tenantrubro"
	"tukifac/pkg/tenantstorage"
	"tukifac/pkg/utils"

	"gorm.io/gorm"
)

type TenantService struct {
	db *gorm.DB
}

func strPtr(s string) *string { return &s }

func NewTenantService() *TenantService {
	return &TenantService{db: database.CentralDB}
}

type CreateTenantInput struct {
	Name          string `json:"name"`
	Email         string `json:"email"`
	Phone         string `json:"phone"`
	RUC           string `json:"ruc"`
	Plan          string `json:"plan"`
	Slug          string `json:"slug"`
	Address       string `json:"address"`
	Ubigeo        string `json:"ubigeo"` // código 6 dígitos del distrito
	AdminEmail    string `json:"admin_email"`
	AdminPassword string `json:"admin_password"`
	// SubscriptionMonths duración de la suscripción inicial. Toda empresa nace con una
	// suscripción —las gratuitas también, vinculadas al plan gratis—, así que 0 se corrige a 1
	// en vez de saltarse el alta.
	SubscriptionMonths int `json:"subscription_months"`
	// SubscriptionBonusMonths meses de cortesía (gratis) que se suman a la vigencia. Solo con
	// suscripción de 12 meses; el cobro no cambia (ver saas.ValidateBonusMonths).
	SubscriptionBonusMonths int `json:"subscription_bonus_months"`
	// StartDate opcional (YYYY-MM-DD): la empresa se registra hoy pero su suscripción/primer
	// cobro puede arrancar unos días después. Vacío = arranca hoy (comportamiento de siempre).
	// Debe ser hoy o una fecha futura — se valida al crear la suscripción.
	StartDate      string `json:"start_date"`
	Rubro          string `json:"rubro"`           // general | gastronomico
	TaxpayerRegime string `json:"taxpayer_regime"` // general | nrus — régimen tributario del contribuyente
}

// Create provisioning completo y transaccional (rollback automático si falla cualquier paso).
func (s *TenantService) Create(input CreateTenantInput) (tenant *database.Tenant, err error) {
	if input.Name == "" {
		return nil, errors.New("el nombre es requerido")
	}
	if input.AdminEmail == "" || input.AdminPassword == "" {
		return nil, errors.New("email y contraseña del administrador son requeridos")
	}
	// Sin esto, Address/Ubigeo vacíos caían en el default de conveniencia "Arequipa" / "040101"
	// (pkg/database/tenant_contact_defaults.go, pensado solo para no romper la emisión SUNAT de
	// tenants de prueba) y terminaba impreso como domicilio fiscal real de empresas de otras
	// regiones. El frontend ya lo exige, pero se valida también acá por si algún otro caller
	// (API interna, importación masiva, etc.) pasa por alto ese formulario.
	if strings.TrimSpace(input.Address) == "" {
		return nil, errors.New("la dirección es requerida")
	}
	if strings.TrimSpace(input.Ubigeo) == "" {
		return nil, errors.New("debe seleccionar departamento, provincia y distrito")
	}

	slug, err := resolveCreateSlug(input)
	if err != nil {
		return nil, err
	}
	if config.AppConfig != nil && config.AppConfig.IsReservedSubdomain(slug) {
		return nil, fmt.Errorf("el subdominio %q está reservado (api, app, www, etc.). Elige otro identificador", slug)
	}
	var slugCount int64
	if err = s.db.Unscoped().Model(&database.Tenant{}).Where("slug = ?", slug).Count(&slugCount).Error; err != nil {
		return nil, err
	}
	if slugCount > 0 {
		return nil, errors.New("ya existe una empresa con ese subdominio. Elige otro identificador")
	}

	// Bug reportado: el RUC nunca se validaba como único (solo el slug) — se pudieron crear
	// dos tenants con el mismo RUC (misma empresa registrada dos veces). La columna tampoco
	// tenía índice en BD (ver RUC en pkg/database/migrations.go), así que este chequeo es el
	// único resguardo real hasta que el próximo AutoMigrate cree el índice único.
	ruc := strings.TrimSpace(input.RUC)
	if ruc != "" {
		var rucCount int64
		if err = s.db.Unscoped().Model(&database.Tenant{}).Where("ruc = ?", ruc).Count(&rucCount).Error; err != nil {
			return nil, err
		}
		if rucCount > 0 {
			return nil, errors.New("ya existe una empresa registrada con ese RUC")
		}
	}

	// Sin default: el catálogo de planes lo define el superadmin y no tiene por qué existir
	// uno llamado «trial». Antes se asumía ese nombre y el alta fallaba con un error opaco de
	// plan no encontrado en vez de decir que faltaba elegirlo.
	plan := strings.TrimSpace(input.Plan)
	if plan == "" {
		return nil, errors.New("debe seleccionar un plan para la empresa")
	}
	months := input.SubscriptionMonths
	if months <= 0 {
		months = 1
	}
	// Se valida antes de crear nada (BD del tenant, usuario admin…): un error aquí no debe dejar una
	// empresa a medio crear.
	if err := saas.ValidateBonusMonths(months, input.SubscriptionBonusMonths); err != nil {
		return nil, err
	}
	var startDate *time.Time
	if sd := strings.TrimSpace(input.StartDate); sd != "" {
		t, parseErr := time.ParseInLocation("2006-01-02", sd, saas.LimaLocation())
		if parseErr != nil {
			return nil, errors.New("fecha de inicio inválida (formato esperado AAAA-MM-DD)")
		}
		startDate = &t
	}

	dbName := "saas_tenant_" + slug
	trialEnd := time.Now().AddDate(0, 0, 30)
	rubro := tenantrubro.Normalize(input.Rubro)
	regime := string(taxregime.Normalize(input.TaxpayerRegime))
	tenant = &database.Tenant{
		Name: input.Name, Slug: slug, DBName: dbName, Plan: plan, Status: "active",
		Email: input.Email, Phone: input.Phone, RUC: ruc, Rubro: rubro,
		TaxpayerRegime: regime,
		Address:        input.Address, Ubigeo: input.Ubigeo, TrialEndsAt: &trialEnd,
	}

	// OJO: con resultados con nombre, `return nil, err` deja `tenant` en nil antes de que corra este defer.
	// Antes se usaba tenant.ID aquí y el rollback terminaba en un panic (nil pointer): el error real
	// del alta se perdía, la empresa quedaba creada en la central y sin BD (incidente 21-22 dic 2026).
	// Por eso el ID se guarda en una variable propia apenas se crea la fila central.
	var provisionedID uint
	defer func() {
		if err != nil {
			database.RollbackTenantProvision(s.db, provisionedID, dbName)
		}
	}()

	// 1. Tenant central
	// Sin RUC se guarda NULL: el índice único admite varios NULL, pero un solo ''.
	central := s.db
	if ruc == "" {
		central = central.Omit("RUC")
	}
	if err = central.Create(tenant).Error; err != nil {
		return nil, fmt.Errorf("creando tenant central: %w", err)
	}
	provisionedID = tenant.ID
	middleware.InvalidateTenantCache(slug)

	seedIn := database.TenantSeedInput{
		AdminEmail: input.AdminEmail, AdminPassword: input.AdminPassword,
		CompanyName: input.Name, RUC: ruc,
		Address: input.Address, Ubigeo: input.Ubigeo,
		Phone: input.Phone, Email: input.Email,
		Rubro:          rubro,
		TaxpayerRegime: regime,
	}

	// 2–4. BD vacía + migraciones versionadas + seed
	if err = engine.ProvisionTenantDB(dbName, tenant.ID, slug, seedIn); err != nil {
		return nil, err
	}

	tenantDB, err := database.GetTenantDB(dbName)
	if err != nil {
		return nil, fmt.Errorf("conectando BD tenant: %w", err)
	}
	defer database.ReleaseTenantDB(dbName)

	roleSvc := usersvc.NewRoleService(tenantDB)
	if err = roleSvc.SeedPermissions(); err != nil {
		return nil, fmt.Errorf("inicializando permisos: %w", err)
	}
	perms, err := roleSvc.AllPermissions()
	if err != nil {
		return nil, fmt.Errorf("listando permisos: %w", err)
	}
	var adminRole database.TenantRole
	if err = tenantDB.Where("name = ?", "Administrador").First(&adminRole).Error; err != nil {
		return nil, fmt.Errorf("rol Administrador: %w", err)
	}
	permIDs := make([]uint, len(perms))
	for i, p := range perms {
		permIDs[i] = p.ID
	}
	if err = roleSvc.SetRolePermissions(adminRole.ID, permIDs); err != nil {
		return nil, fmt.Errorf("asignando permisos al Administrador: %w", err)
	}
	if err = roleSvc.SeedDefaultRolePermissions(); err != nil {
		return nil, fmt.Errorf("asignando permisos por defecto a los roles del sistema: %w", err)
	}

	// 5–6. Suscripción + billing cycle (módulos según plan vía syncTenantModulesFromPlanTx).
	// El descuento lo calcula ProvisionInitialSubscription según el plan y los meses elegidos
	// (PlanCycleDiscount) — ya no se recibe del formulario.
	subNotes := "Suscripción creada al registrar la empresa"
	if input.SubscriptionBonusMonths > 0 {
		subNotes += fmt.Sprintf(" (%d meses + %d de cortesía)", months, input.SubscriptionBonusMonths)
	}
	if _, err = saas.ProvisionInitialSubscriptionWithBonus(
		tenant.ID, plan, months, input.SubscriptionBonusMonths, subNotes, startDate,
	); err != nil {
		return nil, fmt.Errorf("suscripción SaaS: %w", err)
	}

	if tenantrubro.IsGastronomico(rubro) {
		for _, key := range []string{"restaurant", database.ModuleRestaurantSupplies, database.ModuleRestaurantDelivery} {
			if err = database.EnableTenantModule(s.db, tenant.ID, key); err != nil {
				return nil, fmt.Errorf("activando módulo %s: %w", key, err)
			}
		}
	}

	saas.InvalidateTenantCache(tenant.ID)
	return tenant, nil
}

func resolveCreateSlug(input CreateTenantInput) (string, error) {
	if input.Slug != "" {
		return utils.NormalizeSubdomain(input.Slug)
	}
	slug := utils.Slugify(input.Name)
	if slug == "" {
		return "", errors.New("nombre inválido para generar subdominio")
	}
	slug = strings.ReplaceAll(slug, "-", "")
	if len(slug) < 2 {
		slug = utils.Slugify(input.Name)
	}
	return slug, nil
}

// rollbackNewTenant revierte alta parcial (purge central hard delete + drop BD).
func (s *TenantService) rollbackNewTenant(tenantID uint, dbName string) {
	database.RollbackTenantProvision(s.db, tenantID, dbName)
}

// TenantListParams filtros y paginación de empresas.
type TenantListParams struct {
	Query       string
	Status      string
	RegionID    string
	ProvinciaID string
	// CreatedFrom/CreatedTo: filtro por fecha de activación (YYYY-MM-DD, inclusive en ambos
	// extremos). Es created_at del tenant — al registrarse, la empresa se suscribe a un plan
	// obligatoriamente el mismo día, así que created_at hace de "fecha de activación" sin
	// necesidad de mirar la suscripción.
	CreatedFrom string
	CreatedTo   string
	// Filtros sobre la suscripción vigente (la última no cancelada).
	PlanID       uint
	BilledMonths int
	// EndFrom/EndTo: vencimiento (YYYY-MM-DD, inclusive).
	EndFrom string
	EndTo   string
	Rubro   string // general | gastronomico
	SunatEnv string // production | demo
	NoPhone bool
	// Filtros de la ficha comercial.
	Seller  string
	Channel string
	// Onboarding: altas con algún paso pendiente: "any" | "form" | "training" | "emission".
	Onboarding string
	// Training filtra por estado de capacitación (p. ej. "scheduled" para la agenda).
	Training string
	// Sort es una clave de tenantSortColumns; vacía o desconocida = fecha de activación.
	Sort string
	Dir  string // asc | desc; vacía = la natural de la columna
	Page    int
	PerPage int
}

func (s *TenantService) applyTenantFilters(q *gorm.DB, query, status, regionID, provinciaID, createdFrom, createdTo string) *gorm.DB {
	if query != "" {
		like := "%"+query+"%"
		// Columnas calificadas: el listado se une con suscripciones y planes, que repiten nombres.
		q = q.Where("tenants.name LIKE ? OR tenants.slug LIKE ? OR tenants.ruc LIKE ? OR tenants.address LIKE ? OR tenants.email LIKE ? OR tenants.phone LIKE ? OR tp.contact_name LIKE ? OR tp.contact_phone LIKE ?",
			like, like, like, like, like, like, like, like)
	}
	if status != "" {
		q = q.Where("tenants.status = ?", status)
	}
	if regionID != "" && len(regionID) >= 2 {
		prefix := regionID
		if len(prefix) > 2 {
			prefix = prefix[:2]
		}
		q = q.Where("tenants.ubigeo LIKE ?", prefix+"%")
	}
	if provinciaID != "" && len(provinciaID) >= 4 {
		prefix := provinciaID[:4]
		q = q.Where("tenants.ubigeo LIKE ?", prefix+"%")
	}
	if from, err := time.Parse("2006-01-02", createdFrom); err == nil {
		q = q.Where("tenants.created_at >= ?", from)
	}
	if to, err := time.Parse("2006-01-02", createdTo); err == nil {
		q = q.Where("tenants.created_at < ?", to.AddDate(0, 0, 1))
	}
	return q
}

// currentSubscriptionJoin une cada empresa con su suscripción vigente (misma regla que
// computeTenantView: la última no cancelada).
const currentSubscriptionJoin = `LEFT JOIN saas_subscriptions cs ON cs.id = (
	SELECT s.id FROM saas_subscriptions s
	WHERE s.tenant_id = tenants.id AND s.status <> 'cancelled'
	ORDER BY s.created_at DESC, s.id DESC LIMIT 1)`

const tenantProfileJoin = "LEFT JOIN saas_tenant_profiles tp ON tp.tenant_id = tenants.id"

type tenantSort struct {
	column string
	desc   bool // dirección natural
}

// tenantSortColumns es la lista blanca de orden: el valor de `sort` nunca llega al SQL.
var tenantSortColumns = map[string]tenantSort{
	"name":       {column: "tenants.name"},
	"ruc":        {column: "tenants.ruc"},
	"status":     {column: "tenants.status"},
	"created_at": {column: "tenants.created_at", desc: true},
	"plan":       {column: "sp.name"},
	"cycle":      {column: "cs.billed_months", desc: true},
	"end_date":   {column: "cs.end_date"},
	// NULLIF: una ficha guardada sin vendedor/canal cuenta como sin dato (va al final).
	"seller":  {column: "NULLIF(tp.seller, '')"},
	"channel": {column: "NULLIF(tp.channel, '')"},
	"training": {column: "NULLIF(tp.training_at, '')"},
}

func tenantOrder(sortKey, dir string) string {
	s, ok := tenantSortColumns[sortKey]
	if !ok {
		s = tenantSortColumns["created_at"]
	}
	desc := s.desc
	switch dir {
	case "asc":
		desc = false
	case "desc":
		desc = true
	}
	direction := " ASC"
	if desc {
		direction = " DESC"
	}
	// Sin dato (empresa sin suscripción) siempre al final; el id desempata para que la
	// paginación no repita ni salte filas.
	return "(" + s.column + " IS NULL) ASC, " + s.column + direction + ", tenants.id DESC"
}

func applySubscriptionFilters(q *gorm.DB, p TenantListParams) *gorm.DB {
	if p.PlanID > 0 {
		q = q.Where("cs.plan_id = ?", p.PlanID)
	}
	if p.BilledMonths > 0 {
		q = q.Where("cs.billed_months = ?", p.BilledMonths)
	}
	// time.Local: la misma zona con que el driver escribe end_date (ver SubscriptionService.List).
	if from, err := time.ParseInLocation("2006-01-02", p.EndFrom, time.Local); err == nil {
		q = q.Where("cs.end_date >= ?", from)
	}
	if to, err := time.ParseInLocation("2006-01-02", p.EndTo, time.Local); err == nil {
		q = q.Where("cs.end_date < ?", to.AddDate(0, 0, 1))
	}
	if p.Rubro != "" {
		q = q.Where("tenants.rubro = ?", p.Rubro)
	}
	switch p.SunatEnv {
	case "production":
		q = q.Where("tenants.sunat_env_mode = ?", "production")
	case "demo":
		q = q.Where("COALESCE(tenants.sunat_env_mode, '') <> ?", "production")
	}
	if p.NoPhone {
		q = q.Where("TRIM(COALESCE(tenants.phone, '')) = ''")
	}
	if p.Seller != "" {
		q = q.Where("tp.seller = ?", p.Seller)
	}
	if p.Channel != "" {
		q = q.Where("tp.channel = ?", p.Channel)
	}
	// "pending" incluye a las empresas sin ficha.
	if p.Training == "pending" {
		q = q.Where("COALESCE(tp.training_status, '') = ''")
	} else if p.Training != "" {
		q = q.Where("tp.training_status = ?", p.Training)
	}
	const (
		noForm     = "COALESCE(tp.form_received, 0) = 0"
		noTraining = "COALESCE(tp.training_status, '') <> 'done'"
		noEmission = "NOT " + hasEmittedSQL
	)
	pending := map[string]string{
		"any":      "(" + noForm + " OR " + noTraining + " OR " + noEmission + ")",
		"form":     noForm,
		"training": noTraining,
		"emission": noEmission,
	}
	if cond, ok := pending[p.Onboarding]; ok {
		// Una empresa dada de baja o desactivada no es un alta por completar.
		q = q.Where(cond).Where("tenants.status <> ?", "inactive").Where("COALESCE(tp.churn_date, '') = ''")
	}
	return q
}

// List devuelve tenants paginados (LIMIT/OFFSET en BD).
func (s *TenantService) List(params TenantListParams) ([]database.Tenant, int64, error) {
	page, perPage := pagination.Normalize(params.Page, params.PerPage)
	q := s.applyTenantFilters(
		s.db.Model(&database.Tenant{}).Joins(currentSubscriptionJoin).Joins(tenantProfileJoin),
		params.Query, params.Status, params.RegionID, params.ProvinciaID,
		params.CreatedFrom, params.CreatedTo,
	)
	q = applySubscriptionFilters(q, params)

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var tenants []database.Tenant
	err := q.Select("tenants.*").
		Joins("LEFT JOIN saas_plans sp ON sp.id = cs.plan_id").
		Order(tenantOrder(params.Sort, params.Dir)).
		Limit(perPage).
		Offset(pagination.Offset(page, perPage)).
		Find(&tenants).Error
	return tenants, total, err
}

// BillingEnabledByTenantIDs devuelve un mapa tenant_id -> true si el tenant tiene el módulo billing habilitado.
func (s *TenantService) BillingEnabledByTenantIDs(ids []uint) (map[uint]bool, error) {
	if len(ids) == 0 {
		return map[uint]bool{}, nil
	}
	var mods []database.TenantModule
	if err := s.db.Where("tenant_id IN ? AND module_key = ? AND enabled = ?", ids, "billing", true).Find(&mods).Error; err != nil {
		return nil, err
	}
	out := make(map[uint]bool)
	for _, m := range mods {
		out[m.TenantID] = true
	}
	return out, nil
}

// TenantPlanRef identifica el plan de un tenant contra el catálogo SaaS.
// La columna tenants.plan es texto libre; el vínculo real es saas_subscriptions.plan_id.
type TenantPlanRef struct {
	PlanID   uint   `json:"plan_id"`
	PlanName string `json:"plan_name"`
}

// PlanRefsByTenantIDs resuelve el plan de cada tenant en dos consultas (sin N+1).
//
// Prioriza la suscripción vigente, que es la fuente de verdad del SaaS; si el tenant no
// tiene ninguna (datos antiguos), cae al nombre guardado en tenants.plan resuelto contra
// el catálogo. Sin esto el panel no puede preseleccionar el plan por identidad.
func (s *TenantService) PlanRefsByTenantIDs(ids []uint, planNames map[uint]string) (map[uint]TenantPlanRef, error) {
	out := make(map[uint]TenantPlanRef)
	if len(ids) == 0 {
		return out, nil
	}

	var plans []database.SaasPlan
	if err := s.db.Find(&plans).Error; err != nil {
		return nil, err
	}
	byID := make(map[uint]database.SaasPlan, len(plans))
	byLowerName := make(map[string]database.SaasPlan, len(plans))
	for _, p := range plans {
		byID[p.ID] = p
		byLowerName[strings.ToLower(strings.TrimSpace(p.Name))] = p
	}

	var subs []database.SaasSubscription
	if err := s.db.Where("tenant_id IN ?", ids).
		Where("status NOT IN ?", []string{database.SaasSubCancelled}).
		Order("created_at desc").Find(&subs).Error; err != nil {
		return nil, err
	}
	for _, sub := range subs {
		if _, seen := out[sub.TenantID]; seen {
			continue // Order desc: la primera es la vigente.
		}
		if p, ok := byID[sub.PlanID]; ok {
			out[sub.TenantID] = TenantPlanRef{PlanID: p.ID, PlanName: p.Name}
		}
	}

	// Respaldo por nombre para tenants sin suscripción registrada.
	for _, id := range ids {
		if _, ok := out[id]; ok {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(planNames[id]))
		if p, ok := byLowerName[name]; ok {
			out[id] = TenantPlanRef{PlanID: p.ID, PlanName: p.Name}
		}
	}
	return out, nil
}

func (s *TenantService) GetByID(id uint) (*database.Tenant, error) {
	var tenant database.Tenant
	if err := s.db.First(&tenant, id).Error; err != nil {
		return nil, err
	}
	return &tenant, nil
}

func (s *TenantService) Update(id uint, input database.Tenant) error {
	// Obtener plan y db actuales (plan para detectar cambio; db_name para propagar el régimen).
	var current database.Tenant
	s.db.Select("plan", "db_name").First(&current, id)

	// El plan se valida contra el catálogo antes de escribir nada: antes se guardaba
	// cualquier texto y syncModulesByPlanName fallaba en silencio, dejando al tenant con
	// un plan inexistente y sin módulos actualizados.
	var newPlan *database.SaasPlan
	if strings.TrimSpace(input.Plan) != "" {
		var plan database.SaasPlan
		if err := s.db.Where("LOWER(name) = LOWER(?)", strings.TrimSpace(input.Plan)).
			First(&plan).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("el plan %q no existe en el catálogo SaaS", input.Plan)
			}
			return err
		}
		if !plan.Active {
			return fmt.Errorf("el plan %q está inactivo", plan.Name)
		}
		newPlan = &plan
	}

	// Mismo chequeo que en Create: sin esto, editar el RUC de un tenant puede hacerlo
	// colisionar con el de otro (bug reportado — dos tenants terminaron con el mismo RUC).
	ruc := strings.TrimSpace(input.RUC)
	if ruc != "" {
		var rucCount int64
		if err := s.db.Unscoped().Model(&database.Tenant{}).
			Where("ruc = ? AND id <> ?", ruc, id).Count(&rucCount).Error; err != nil {
			return err
		}
		if rucCount > 0 {
			return errors.New("ya existe una empresa registrada con ese RUC")
		}
	}

	updates := map[string]interface{}{
		"name":    input.Name,
		"email":   input.Email,
		"phone":   input.Phone,
		"ruc":     nil, // NULL si queda sin RUC (ver Create)
		"status":  input.Status,
		"address": input.Address,
		"ubigeo":  input.Ubigeo,
	}
	if ruc != "" {
		updates["ruc"] = ruc
	}
	if newPlan != nil {
		// Nombre canónico del catálogo, no el que mandó el formulario: así deja de haber
		// mezcla de mayúsculas ("Basic" vs "basic") en la misma columna.
		updates["plan"] = newPlan.Name
	}
	// Régimen tributario: se persiste en el tenant central y se propaga a la config
	// del tenant (fuente que lee el gate de emisión y las capabilities del frontend).
	regime := ""
	if strings.TrimSpace(input.TaxpayerRegime) != "" {
		regime = string(taxregime.Normalize(input.TaxpayerRegime))
		updates["taxpayer_regime"] = regime
	}
	err := s.db.Model(&database.Tenant{}).Where("id = ?", id).Updates(updates).Error
	if err != nil {
		return err
	}
	if regime != "" && strings.TrimSpace(current.DBName) != "" {
		if tdb, e := database.GetTenantDB(current.DBName); e == nil {
			_ = tdb.Model(&database.TenantCompanyConfig{}).Where("id > 0").
				Update("taxpayer_regime", regime).Error
			database.ReleaseTenantDB(current.DBName)
		}
	}

	// Si el plan cambió: módulos y suscripción vigente. Sin repuntar la suscripción, la
	// vista de Empresas mostraba un plan y la de Suscripciones otro, porque el vínculo
	// real (saas_subscriptions.plan_id) se quedaba en el plan anterior.
	if newPlan != nil && !strings.EqualFold(newPlan.Name, current.Plan) {
		s.syncModulesByPlanName(id, newPlan.Name)
		if err := s.repointActiveSubscription(id, newPlan.ID); err != nil {
			return err
		}
	}

	var updated database.Tenant
	if err := s.db.Select("slug").First(&updated, id).Error; err == nil {
		middleware.InvalidateTenantCache(updated.Slug)
	}
	return nil
}

// repointActiveSubscription apunta la suscripción vigente al nuevo plan.
//
// Solo cambia plan_id: fechas, ciclo y estado se conservan, porque cambiar el plan desde
// Empresas es una corrección administrativa, no un cobro. Si el tenant no tiene ninguna
// suscripción no se inventa una: ese alta pertenece al flujo de pagos.
func (s *TenantService) repointActiveSubscription(tenantID, planID uint) error {
	var sub database.SaasSubscription
	err := s.db.Where("tenant_id = ?", tenantID).
		Where("status NOT IN ?", []string{database.SaasSubCancelled}).
		Order("created_at desc").First(&sub).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if sub.PlanID == planID {
		return nil
	}
	return s.db.Model(&database.SaasSubscription{}).
		Where("id = ?", sub.ID).
		Update("plan_id", planID).Error
}

// syncModulesByPlanName encuentra el SaasPlan correspondiente al nombre y sincroniza TenantModule
func (s *TenantService) syncModulesByPlanName(tenantID uint, planName string) {
	var plan database.SaasPlan
	// Buscar plan por nombre (case-insensitive)
	if err := s.db.Where("LOWER(name) = LOWER(?)", planName).First(&plan).Error; err != nil {
		return // Plan no encontrado en saas_plans, omitir sincronización
	}

	var planModules []database.SaasPlanModule
	s.db.Where("plan_id = ?", plan.ID).Find(&planModules)

	planSet := make(map[string]bool)
	for _, pm := range planModules {
		planSet[pm.ModuleKey] = true
	}

	// Desactivar todos los módulos del tenant primero
	s.db.Model(&database.TenantModule{}).
		Where("tenant_id = ?", tenantID).
		Update("enabled", false)

	// Activar sólo los módulos del nuevo plan
	for key := range planSet {
		var tm database.TenantModule
		if err := s.db.Where("tenant_id = ? AND module_key = ?", tenantID, key).First(&tm).Error; err != nil {
			s.db.Create(&database.TenantModule{
				TenantID:   tenantID,
				ModuleKey:  key,
				Enabled:    true,
				ConfigJSON: strPtr("{}"),
			})
		} else {
			s.db.Model(&tm).Update("enabled", true)
		}
	}
}

func (s *TenantService) SetStatus(id uint, status string) error {
	if status == "inactive" {
		var tenant database.Tenant
		if err := s.db.First(&tenant, id).Error; err != nil {
			return err
		}
		database.RemoveTenantFromPool(tenant.DBName)
	}
	return s.db.Model(&database.Tenant{}).Where("id = ?", id).Update("status", status).Error
}

func (s *TenantService) GetModules(tenantID uint) ([]database.TenantModule, error) {
	var modules []database.TenantModule
	err := s.db.Where("tenant_id = ?", tenantID).Find(&modules).Error
	return modules, err
}

// SetModule: activación/desactivación MANUAL de un módulo a un tenant por el superadmin
// (cortesía o revocación puntual). Marca source='manual' para que la decisión sobreviva a la
// reconciliación con el plan (ver saas.ReconcileTenantModulesFromPlan).
// SetRestaurantRecipes enciende o apaga insumos y recetas (restaurant_recipes) en la BD de una empresa.
func (s *TenantService) SetRestaurantRecipes(tenantID uint, enabled bool) error {
	var tenant database.Tenant
	if err := s.db.First(&tenant, tenantID).Error; err != nil {
		return errors.New("empresa no encontrada")
	}
	tenantDB, err := database.GetTenantDB(tenant.DBName)
	if err != nil {
		return fmt.Errorf("conectando BD del tenant: %w", err)
	}
	defer database.ReleaseTenantDB(tenant.DBName)
	return database.SetRecipesEnabled(tenantDB, enabled)
}

// GetRestaurantRecipes: estado del módulo de una empresa. available=false si su BD aún no tiene la migración V195.
func (s *TenantService) GetRestaurantRecipes(tenantID uint) (enabled, available bool, err error) {
	var tenant database.Tenant
	if err := s.db.First(&tenant, tenantID).Error; err != nil {
		return false, false, errors.New("empresa no encontrada")
	}
	tenantDB, err := database.GetTenantDB(tenant.DBName)
	if err != nil {
		return false, false, fmt.Errorf("conectando BD del tenant: %w", err)
	}
	defer database.ReleaseTenantDB(tenant.DBName)
	if !tenantDB.Migrator().HasColumn(&database.TenantRestaurantSetting{}, "recipes_enabled") {
		return false, false, nil
	}
	return database.RecipesEnabled(tenantDB), true, nil
}

// WeeklyNoticePreviewHours: cuánto dura la vista previa del aviso semanal antes de apagarse sola.
const WeeklyNoticePreviewHours = 24

// SetWeeklyNoticePreview activa (por 24 h) o apaga la vista previa del aviso semanal de comprobantes aceptados para una
// empresa. No toca el aviso automático de los viernes, que sigue saliendo para todos. Devuelve el vencimiento (nil si se apagó).
func (s *TenantService) SetWeeklyNoticePreview(tenantID uint, enabled bool) (*time.Time, error) {
	var until *time.Time
	if enabled {
		t := time.Now().Add(WeeklyNoticePreviewHours * time.Hour)
		until = &t
	}
	res := s.db.Model(&database.Tenant{}).Where("id = ?", tenantID).Update("weekly_notice_preview_until", until)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, errors.New("empresa no encontrada")
	}
	return until, nil
}

// GetWeeklyNoticePreview: vencimiento de la vista previa (nil si no está activa o ya venció).
func (s *TenantService) GetWeeklyNoticePreview(tenantID uint) (*time.Time, error) {
	var tenant database.Tenant
	if err := s.db.Select("id", "weekly_notice_preview_until").First(&tenant, tenantID).Error; err != nil {
		return nil, errors.New("empresa no encontrada")
	}
	if tenant.WeeklyNoticePreviewUntil == nil || !tenant.WeeklyNoticePreviewUntil.After(time.Now()) {
		return nil, nil
	}
	return tenant.WeeklyNoticePreviewUntil, nil
}

func (s *TenantService) SetModule(tenantID uint, moduleKey string, enabled bool) error {
	var mod database.TenantModule
	err := s.db.Where("tenant_id = ? AND module_key = ?", tenantID, moduleKey).First(&mod).Error
	if err != nil {
		return s.db.Create(&database.TenantModule{
			TenantID:   tenantID,
			ModuleKey:  moduleKey,
			Enabled:    enabled,
			Source:     "manual",
			ConfigJSON: strPtr("{}"),
		}).Error
	}
	if e := s.db.Model(&mod).Updates(map[string]interface{}{"enabled": enabled, "source": "manual"}).Error; e != nil {
		return e
	}
	saas.InvalidateTenantCache(tenantID)
	return nil
}

// RunMigrations ejecuta las migraciones del tenant (tablas/columnas nuevas) y opcionalmente el seed de permisos si no existen.
func (s *TenantService) RunMigrations(tenantID uint) error {
	tenant, err := s.GetByID(tenantID)
	if err != nil {
		return err
	}
	if err := engine.MigrateTenantIncremental(tenant.ID, tenant.Slug, tenant.DBName); err != nil {
		return fmt.Errorf("migrando esquema: %w", err)
	}
	tenantDB, err := database.GetTenantDB(tenant.DBName)
	if err != nil {
		return fmt.Errorf("conectando BD del tenant: %w", err)
	}
	// Asegurar que permisos existan (tenants creados antes de este cambio pueden no tenerlos)
	roleSvc := usersvc.NewRoleService(tenantDB)
	if err := roleSvc.SeedPermissions(); err != nil {
		return fmt.Errorf("inicializando permisos: %w", err)
	}
	var adminRole database.TenantRole
	if err := tenantDB.Where("name = ?", "Administrador").First(&adminRole).Error; err == nil {
		perms, _ := roleSvc.AllPermissions()
		permIDs := make([]uint, len(perms))
		for i, p := range perms {
			permIDs[i] = p.ID
		}
		_ = roleSvc.SetRolePermissions(adminRole.ID, permIDs)
	}
	return nil
}

// RunMigrationsAll ejecuta migraciones para todos los tenants activos (no detiene en el primero fallido).
func (s *TenantService) RunMigrationsAll() (database.MigrateSummary, error) {
	esummary := engine.MigrateTenantsBatch(true, nil)
	summary := database.MigrateSummary{Success: esummary.Success, Failed: esummary.Failed}
	for _, f := range summary.Failed {
		if f.Slug == "(list)" {
			return summary, f.Err
		}
	}
	return summary, nil
}

// BackfillInfo describe un backfill disponible para el panel central.
type BackfillInfo struct {
	Version     int    `json:"version"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ListBackfills backfills registrados (run-once, idempotentes).
func (s *TenantService) ListBackfills() []BackfillInfo {
	out := make([]BackfillInfo, 0, len(tenantbackfills.TenantBackfills))
	for _, b := range tenantbackfills.TenantBackfills {
		out = append(out, BackfillInfo{
			Version:     b.Version(),
			Name:        b.Name(),
			Description: tenantbackfills.DescriptionOf(b),
		})
	}
	return out
}

// RunBackfill ejecuta un backfill en un tenant. version <= 0 = todos los registrados.
// Idempotente: el runner salta los ya aplicados en ese tenant.
func (s *TenantService) RunBackfill(tenantID uint, version int) error {
	tenant, err := s.GetByID(tenantID)
	if err != nil {
		return err
	}
	summary := engine.RunBackfillFleet(engine.BackfillOptions{
		Version:    version,
		TenantSlug: tenant.Slug,
		Workers:    1,
	})
	for _, f := range summary.Failed {
		return f.Err
	}
	return nil
}

// RunBackfillAll ejecuta un backfill en toda la flota. version <= 0 = todos los registrados.
func (s *TenantService) RunBackfillAll(version int) database.MigrateSummary {
	esummary := engine.RunBackfillFleet(engine.BackfillOptions{
		Version:    version,
		ActiveOnly: true,
	})
	return database.MigrateSummary{Success: esummary.Success, Failed: esummary.Failed}
}

// CleanupAbandonedQuickSales cancela las ventas rápidas abandonadas de un tenant y saca sus
// comandas de la cocina. Re-ejecutable (mantenimiento recurrente). Devuelve cuántas se
// cancelaron.
func (s *TenantService) CleanupAbandonedQuickSales(tenantID uint) (int64, error) {
	tenant, err := s.GetByID(tenantID)
	if err != nil {
		return 0, err
	}
	tdb, err := database.GetTenantDB(tenant.DBName)
	if err != nil {
		return 0, fmt.Errorf("conectando BD del tenant: %w", err)
	}
	defer database.ReleaseTenantDB(tenant.DBName)
	return restaurantsvc.New(tdb).CleanupAbandonedQuickSales()
}

// CleanupAbandonedQuickSalesFleet corre la limpieza en todos los tenants activos.
// No se detiene en el primero que falle; reporta el total cancelado y los que fallaron.
func (s *TenantService) CleanupAbandonedQuickSalesFleet() (cleaned int64, failed []string) {
	var tenants []database.Tenant
	s.db.Where("status = ?", "active").Find(&tenants)
	for _, t := range tenants {
		tdb, release, err := database.GetTenantDBBackground(t.DBName)
		if err != nil {
			failed = append(failed, t.Slug)
			continue
		}
		n, err := restaurantsvc.New(branchscope.System(tdb, "superadmin: limpieza de ventas rápidas abandonadas")).CleanupAbandonedQuickSales()
		release()
		if err != nil {
			failed = append(failed, t.Slug)
			continue
		}
		cleaned += n
	}
	return cleaned, failed
}

func (s *TenantService) Stats() (map[string]int64, error) {
	stats := make(map[string]int64)
	var total, active, inactive, suspended int64
	s.db.Model(&database.Tenant{}).Count(&total)
	s.db.Model(&database.Tenant{}).Where("status = ?", "active").Count(&active)
	s.db.Model(&database.Tenant{}).Where("status = ?", "inactive").Count(&inactive)
	s.db.Model(&database.Tenant{}).Where("status = ?", database.TenantStatusSuspended).Count(&suspended)
	stats["total"] = total
	stats["active"] = active
	stats["inactive"] = inactive
	stats["suspended"] = suspended

	// Conteo por plan REAL (suscripción vigente), no por la columna legacy tenants.plan que se
	// desincroniza. Dinámico: una clave "plan_<nombre>" por cada plan del catálogo.
	planName := map[uint]string{}
	var plans []database.SaasPlan
	s.db.Find(&plans)
	for _, p := range plans {
		planName[p.ID] = p.Name
	}
	var tenants []database.Tenant
	s.db.Select("id").Find(&tenants)
	// Suscripciones vigentes de todos los tenants en UNA consulta (antes una por tenant: cientos de viajes a la BD por carga).
	var subs []database.SaasSubscription
	if err := s.db.Select("tenant_id", "plan_id").
		Where("status NOT IN ?", []string{database.SaasSubCancelled}).
		Order("created_at desc, id asc").Find(&subs).Error; err != nil {
		return nil, err
	}
	currentPlan := make(map[uint]uint, len(tenants))
	for _, sub := range subs {
		if _, seen := currentPlan[sub.TenantID]; !seen {
			currentPlan[sub.TenantID] = sub.PlanID // orden descendente: la primera es la vigente
		}
	}
	byPlan := map[string]int64{}
	for _, t := range tenants {
		planID, ok := currentPlan[t.ID]
		if !ok {
			byPlan["sin_plan"]++
			continue
		}
		name := strings.ToLower(strings.TrimSpace(planName[planID]))
		if name == "" {
			name = "desconocido"
		}
		byPlan[name]++
	}
	for name, cnt := range byPlan {
		stats["plan_"+name] = cnt
	}
	// Compat: claves legacy que el dashboard aún consume (se migran a plan_* en Fase 2).
	stats["trial"] = byPlan["trial"]
	stats["basic"] = byPlan["basic"]
	stats["pro"] = byPlan["pro"]
	return stats, nil
}

// DestroyTenantInput cuerpo para eliminación completa (clave de operaciones + confirmación de slug).
type DestroyTenantInput struct {
	OperationsKey string `json:"operations_key"`
	ConfirmSlug   string `json:"confirm_slug"`
}

// DestroyTenantResult resumen de la eliminación física.
type DestroyTenantResult struct {
	TenantID      uint     `json:"tenant_id"`
	Slug          string   `json:"slug"`
	DBName        string   `json:"db_name"`
	DBDropped     bool     `json:"db_dropped"`
	CentralPurged bool     `json:"central_purged"`
	PathsRemoved  []string `json:"paths_removed"`
	FileErrors    []string `json:"file_errors,omitempty"`
}

// DestroyTenantComplete elimina BD tenant, datos centrales y archivos locales (no toca Lycet/SUNAT externo).
func (s *TenantService) DestroyTenantComplete(id uint, input DestroyTenantInput) (*DestroyTenantResult, error) {
	if err := saas.VerifyOperationsKey(input.OperationsKey); err != nil {
		return nil, err
	}
	var tenant database.Tenant
	if err := s.db.Unscoped().First(&tenant, id).Error; err != nil {
		return nil, err
	}
	if strings.TrimSpace(input.ConfirmSlug) != tenant.Slug {
		return nil, errors.New("confirm_slug no coincide con el subdominio del tenant")
	}

	res := &DestroyTenantResult{
		TenantID: tenant.ID,
		Slug:     tenant.Slug,
		DBName:   tenant.DBName,
	}

	database.RemoveTenantFromPool(tenant.DBName)
	if err := database.DropTenantDB(tenant.DBName); err != nil {
		return nil, fmt.Errorf("eliminar BD tenant: %w", err)
	}
	res.DBDropped = true

	invBase := ""
	if config.AppConfig != nil {
		invBase = config.AppConfig.InvoiceStoragePath
	}
	removed, fileErrs := tenantstorage.RemoveAllTenantFiles(tenant.ID, tenant.RUC, invBase)
	res.PathsRemoved = removed
	for _, e := range fileErrs {
		res.FileErrors = append(res.FileErrors, e.Error())
	}

	if err := database.PurgeTenantCentralData(s.db, tenant.ID); err != nil {
		return res, fmt.Errorf("purge central: %w", err)
	}
	res.CentralPurged = true
	middleware.InvalidateTenantCache(tenant.Slug)
	saas.InvalidateTenantCache(tenant.ID)
	return res, nil
}

// MasterAccessResult respuesta del acceso maestro al ERP web del tenant.
type MasterAccessResult struct {
	TenantURL string
	Token     string
	// Code: código de canje de UN SOLO USO (30 s) que va en la URL de la página en lugar del JWT (pkg/mastercode).
	Code string
}

// MasterAccess genera JWT del usuario propietario del tenant para soporte técnico (ERP web).
func (s *TenantService) MasterAccess(tenantID, saUserID uint, saEmail, clientIP string) (*MasterAccessResult, error) {
	tenant, err := s.GetByID(tenantID)
	if err != nil {
		return nil, errors.New("tenant no encontrado")
	}

	tenantDB, err := database.GetTenantDB(tenant.DBName)
	if err != nil {
		return nil, fmt.Errorf("conectando BD tenant: %w", err)
	}
	defer database.ReleaseTenantDB(tenant.DBName)

	ownerID, ok, err := database.TenantOwnerUserID(tenantDB)
	if err != nil {
		return nil, fmt.Errorf("obteniendo usuario propietario: %w", err)
	}
	if !ok || ownerID == 0 {
		return nil, errors.New("no se encontró el usuario propietario del tenant")
	}

	user, legacyBranch, err := database.LoadTenantUserForBranch(tenantDB, ownerID)
	if err != nil {
		return nil, errors.New("usuario propietario no encontrado")
	}
	if !user.Active {
		return nil, errors.New("el usuario propietario está inactivo")
	}

	session, err := authsvc.DefaultIssuer().Issue(tenant, tenantDB, user, authsvc.IssueOpts{
		Kind:             authsvc.KindMasterAccess,
		Legacy:           legacyBranch,
		MasterActorID:    saUserID,
		MasterActorEmail: saEmail,
	})
	if err != nil {
		return nil, fmt.Errorf("generando sesión: %w", err)
	}

	payload, _ := json.Marshal(map[string]interface{}{
		"superadmin_id":    saUserID,
		"superadmin_email": saEmail,
		"tenant_slug":      tenant.Slug,
		"owner_user_id":    user.ID,
		"owner_email":      user.Email,
	})
	database.WriteAuditLogTx(s.db, &database.AuditLog{
		TenantID:  tenant.ID,
		UserID:    saUserID,
		Action:    "master_access",
		Entity:    "tenant_user",
		EntityID:  user.ID,
		Payload:   string(payload),
		IPAddress: clientIP,
	})

	rootDomain := ""
	if config.AppConfig != nil {
		rootDomain = config.AppConfig.AppDomain
	}
	code, err := mastercode.Issue(context.Background(), tenant.Slug, session.Token)
	if err != nil {
		return nil, fmt.Errorf("generando código de acceso: %w", err)
	}
	return &MasterAccessResult{
		TenantURL: domains.TenantURL(tenant.Slug, rootDomain),
		Token:     session.Token,
		Code:      code,
	}, nil
}
