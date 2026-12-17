package middleware

import "strings"

// Productos del usuario (claims.Prod).
const (
	ProdTukifac  = "tukifac"
	ProdTukichef = "tukichef"
)

// ProductOf producto del usuario. Los tokens anteriores a V212 no traen `prod`: se infiere del acceso por PIN,
// que solo existe para el personal operativo de Tukichef.
func ProductOf(claims *TenantClaims) string {
	if claims == nil {
		return ""
	}
	if claims.Prod != "" {
		return claims.Prod
	}
	if claims.AuthMethod == "pin" {
		return ProdTukichef
	}
	return ProdTukifac
}

// IsRestaurantSession indica si la sesión es operativa de Tukichef y por tanto puede entrar por el puente de
// restaurante a los endpoints compartidos con el ERP (ventas, caja, contactos, facturación…).
func IsRestaurantSession(claims *TenantClaims) bool {
	if claims == nil {
		return false
	}
	return claims.AuthMethod == "pin" || claims.EmployeeType != "" || claims.Prod == ProdTukichef
}

// erpOnlyPrefixes pantallas de administración del ERP que Tukichef no usa (verificado contra las llamadas de
// frontend_restaurant_tenant). Lista de denegación a propósito: una lista de permitidos rompería a Tukichef
// si agrega una llamada nueva.
var erpOnlyPrefixes = []string{
	"/api/users", "/api/roles", "/api/permissions", "/api/modules", "/api/accounting", "/api/fleet",
	"/api/ecommerce", "/api/memberships", "/api/quotations", "/api/purchase-orders", "/api/purchases",
	"/api/payables", "/api/receivables",
}

// productPathDenied: el personal operativo de Tukichef (rol de producto tukichef) no accede a rutas solo-ERP.
// Un administrador que entra a Tukichef con correo y clave tiene rol ERP (prod=tukifac) y no se ve afectado.
func productPathDenied(claims *TenantClaims, path string) bool {
	if claims == nil || claims.Prod != ProdTukichef {
		return false
	}
	for _, p := range erpOnlyPrefixes {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}
