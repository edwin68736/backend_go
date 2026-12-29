package service

import (
	"tukifac/pkg/database"
	"tukifac/pkg/saas"
)

// CurrentByTenants devuelve la suscripción vigente (la última no cancelada, misma regla que
// computeTenantView) de cada empresa, con su estado efectivo y días de mora/gracia, en una
// cantidad fija de consultas. Las empresas sin suscripción no aparecen en el mapa.
func CurrentByTenants(tenants []database.Tenant) (map[uint]SubscriptionDetail, error) {
	out := make(map[uint]SubscriptionDetail, len(tenants))
	if len(tenants) == 0 {
		return out, nil
	}
	ids := make([]uint, 0, len(tenants))
	byID := make(map[uint]database.Tenant, len(tenants))
	for _, t := range tenants {
		ids = append(ids, t.ID)
		byID[t.ID] = t
	}

	var subs []database.SaasSubscription
	if err := database.CentralDB.Where("tenant_id IN ?", ids).
		Where("status NOT IN ?", []string{database.SaasSubCancelled}).
		Order("created_at desc, id desc").Find(&subs).Error; err != nil {
		return nil, err
	}
	var plans []database.SaasPlan
	if err := database.CentralDB.Select("id", "name").Find(&plans).Error; err != nil {
		return nil, err
	}
	planNames := make(map[uint]string, len(plans))
	for _, p := range plans {
		planNames[p.ID] = p.Name
	}

	cfg, _ := saas.LoadSettings()
	now := saas.NowLima()
	for _, sub := range subs {
		if _, done := out[sub.TenantID]; done {
			continue
		}
		tenant := byID[sub.TenantID]
		detail := SubscriptionDetail{SaasSubscription: sub, PlanName: planNames[sub.PlanID], IsCurrent: true}
		detail.Status = saas.ResolveEffectiveStatus(&sub, &tenant, now, cfg.GracePeriodDays)
		enrichSubscriptionDetail(&detail)
		out[sub.TenantID] = detail
	}
	return out, nil
}
