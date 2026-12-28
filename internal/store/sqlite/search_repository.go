package sqlite

import (
	"database/sql/driver"
	driverSQLite "modernc.org/sqlite"
	"strings"
)

func NormalizeSearch(value string) string {
	return strings.Join(strings.Fields(strings.ToLower(value)), " ")
}

func init() {
	driverSQLite.MustRegisterDeterministicScalarFunction("kino_normalize", 1, func(_ *driverSQLite.FunctionContext, args []driver.Value) (driver.Value, error) {
		value, _ := args[0].(string)
		return NormalizeSearch(value), nil
	})
}
