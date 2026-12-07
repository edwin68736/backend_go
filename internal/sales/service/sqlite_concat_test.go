package service

import (
	"database/sql/driver"
	"fmt"
	"strings"

	sqlite3 "github.com/glebarez/go-sqlite"
)

// SQLite de las pruebas no trae CONCAT (MySQL sí) y la búsqueda del listado lo usa.
func init() {
	sqlite3.MustRegisterDeterministicScalarFunction("concat", -1, func(_ *sqlite3.FunctionContext, args []driver.Value) (driver.Value, error) {
		var b strings.Builder
		for _, a := range args {
			fmt.Fprint(&b, a)
		}
		return b.String(), nil
	})
}
