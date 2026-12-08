package sql

import (
	"errors"
	"fmt"
	"strings"
)

// Error is a SQL error with the MySQL error number and SQLSTATE that a
// MySQL client expects.
type Error struct {
	Code  uint16
	State string
	Msg   string
}

func (e *Error) Error() string { return e.Msg }

func sqlErr(code uint16, state, format string, a ...any) *Error {
	return &Error{Code: code, State: state, Msg: fmt.Sprintf(format, a...)}
}

func errNoTable(name string) error {
	return sqlErr(1146, "42S02", "Table '%s' doesn't exist", name)
}

func errDup(val, key string) error {
	return sqlErr(1062, "23000", "Duplicate entry '%s' for key '%s'", val, key)
}

func errNotNull(col string) error {
	return sqlErr(1048, "23000", "Column '%s' cannot be null", col)
}

// ErrorCode returns the MySQL error number, SQLSTATE and message for err.
func ErrorCode(err error) (uint16, string, string) {
	var se *Error
	if errors.As(err, &se) {
		return se.Code, se.State, se.Msg
	}
	var syn *SyntaxError
	if errors.As(err, &syn) {
		if syn.Msg == "Query was empty" {
			return 1065, "42000", syn.Msg
		}
		return 1064, "42000", syn.Error()
	}
	msg := err.Error()
	for _, m := range []struct {
		prefix string
		code   uint16
		state  string
	}{
		{"Unknown column", 1054, "42S22"},
		{"Subquery returns more than 1 row", 1242, "21000"},
		{"Operand should contain", 1241, "21000"},
		{"Incorrect parameter count", 1582, "42000"},
		{"Invalid use of group function", 1111, "HY000"},
		{"Incorrect integer value", 1366, "HY000"},
		{"Incorrect decimal value", 1366, "HY000"},
		{"Incorrect arguments", 1210, "HY000"},
		{"Invalid JSON text", 3140, "22032"},
		{"FUNCTION ", 1305, "42000"},
		{"Column count doesn't match", 1136, "21S01"},
	} {
		if strings.HasPrefix(msg, m.prefix) {
			return m.code, m.state, msg
		}
	}
	return 1105, "HY000", msg
}
