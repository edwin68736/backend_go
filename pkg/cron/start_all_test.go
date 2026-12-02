package cron

import (
	"testing"

	"tukifac/config"
)

// Con el interruptor activo StartAll no arranca ninguna tarea (si arrancara alguna, tocaría la BD/Redis
// y el test fallaría o colgaría): es lo que garantiza una instancia solo-API contra la BD compartida.
func TestStartAll_DisabledDoesNotStartJobs(t *testing.T) {
	if StartAll(&config.Config{DisableBackgroundJobs: true}) {
		t.Fatal("DISABLE_BACKGROUND_JOBS=true no debe arrancar tareas programadas")
	}
}
