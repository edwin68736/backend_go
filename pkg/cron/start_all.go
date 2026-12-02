package cron

import (
	"log/slog"

	"tukifac/config"
	"tukifac/pkg/logger"
)

// StartAll arranca las tareas programadas del backend. Con DISABLE_BACKGROUND_JOBS=true no arranca ninguna
// (instancia solo-API contra la misma BD que otra instancia que sí las corre) y devuelve false.
func StartAll(cfg *config.Config) bool {
	if cfg != nil && cfg.DisableBackgroundJobs {
		if logger.L != nil {
			logger.L.Warn("background_jobs_disabled", slog.String("env", "DISABLE_BACKGROUND_JOBS"))
		}
		return false
	}
	StartSaasScheduler()
	StartExchangeRateScheduler()
	StartFiscalReconcileWorker()
	StartFiscalTenantSnapshotWorker()
	StartEquipShalomAgencySync()
	return true
}
