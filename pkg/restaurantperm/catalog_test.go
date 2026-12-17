package restaurantperm

import "testing"

// El catálogo debe cubrir exactamente AllKeys, y cada rol de sistema debe usar solo claves del catálogo.
func TestCatalogCoversAllKeys(t *testing.T) {
	in := map[string]bool{}
	for _, e := range Catalog {
		if in[e.Key] {
			t.Errorf("clave duplicada %s", e.Key)
		}
		in[e.Key] = true
	}
	for _, k := range AllKeys {
		if !in[k] {
			t.Errorf("AllKeys %s no está en el catálogo", k)
		}
	}
	if len(in) != len(AllKeys) {
		t.Errorf("catálogo %d vs AllKeys %d", len(in), len(AllKeys))
	}
	for _, sr := range SystemRoles {
		for _, k := range SystemRoleKeys(sr.BaseType) {
			if !in[k] {
				t.Errorf("%s usa %s fuera del catálogo", sr.Name, k)
			}
		}
	}
}
