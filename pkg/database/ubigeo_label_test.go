package database

import "testing"

func TestTitleCaseUbigeo(t *testing.T) {
	cases := map[string]string{
		"AREQUIPA":               "Arequipa",
		"CAYARANI":               "Cayarani",
		"SAN JUAN DE LURIGANCHO": "San Juan de Lurigancho",
		"  LA VICTORIA ":         "La Victoria",
		"":                       "",
	}
	for in, want := range cases {
		if got := titleCaseUbigeo(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}
