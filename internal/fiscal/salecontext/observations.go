package salecontext

import "strings"

// ObservationsOnly arma el contexto fiscal de un cobro que solo agrega una observación (p. ej. Tukichef).
// Devuelve nil sin texto, para no crear perfil fiscal. La retención va apagada explícita: con nil el
// motor la auto-sugiere y anotar un texto cambiaría el neto a cobrar.
func ObservationsOnly(observations string) *FiscalContextInput {
	text := strings.TrimSpace(observations)
	if text == "" {
		return nil
	}
	noRetention := false
	return &FiscalContextInput{HasIgvRetention: &noRetention, FiscalObservations: text}
}
