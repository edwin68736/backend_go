package database

import (
	"strings"

	"gorm.io/gorm"
)

// UbigeoLabel devuelve «Departamento - Distrito» (p. ej. «Arequipa - Cayarani») para un ubigeo de 6 dígitos, tal como se
// imprime después de la dirección en los comprobantes. Vacío si el ubigeo está vacío, no existe en el catálogo o las tablas
// de ubigeo no están disponibles: la dirección se imprime sin cambios.
func UbigeoLabel(db *gorm.DB, ubigeo string) string {
	ubigeo = strings.TrimSpace(ubigeo)
	if db == nil || ubigeo == "" || !db.Migrator().HasTable(&UbiDistrito{}) {
		return ""
	}
	var d UbiDistrito
	if err := db.Where("id = ?", ubigeo).First(&d).Error; err != nil || d.ID == "" {
		return ""
	}
	var r UbiRegion
	if err := db.Where("id = ?", d.RegionID).First(&r).Error; err != nil || r.ID == "" {
		return ""
	}
	return titleCaseUbigeo(r.Nombre) + " - " + titleCaseUbigeo(d.Nombre)
}

// titleCaseUbigeo: el catálogo viene en mayúsculas («AREQUIPA»); se imprime «Arequipa». Respeta partículas como «de», «del».
func titleCaseUbigeo(s string) string {
	words := strings.Fields(strings.ToLower(strings.TrimSpace(s)))
	for i, w := range words {
		if i > 0 && (w == "de" || w == "del" || w == "la" || w == "las" || w == "los" || w == "y") {
			continue
		}
		runes := []rune(w)
		runes[0] = []rune(strings.ToUpper(string(runes[0])))[0]
		words[i] = string(runes)
	}
	return strings.Join(words, " ")
}
