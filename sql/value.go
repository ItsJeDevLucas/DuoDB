package sql

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
)

// Value is a SQL value: nil (NULL), int64, uint64, float64, Dec, string or
// []byte. Booleans are int64 0 and 1, as in MySQL.
type Value = any

// Dec is an exact decimal number kept as text, like "1234.50".
type Dec string

const dateTimeFmt = "2006-01-02 15:04:05"

func boolVal(b bool) Value {
	if b {
		return int64(1)
	}
	return int64(0)
}

// truthy is MySQL's notion of true: non-zero, and NULL is not true.
func truthy(v Value) (bool, bool) {
	switch x := v.(type) {
	case nil:
		return false, false
	case int64:
		return x != 0, true
	case uint64:
		return x != 0, true
	case float64:
		return x != 0, true
	case Dec:
		f, _ := strconv.ParseFloat(string(x), 64)
		return f != 0, true
	case string:
		f, _ := parseNumPrefix(x)
		return f != 0, true
	case []byte:
		f, _ := parseNumPrefix(string(x))
		return f != 0, true
	}
	return false, false
}

// parseNumPrefix reads the leading number of s like MySQL does ("12abc" is 12).
func parseNumPrefix(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	end := 0
	seenDigit, seenDot, seenE := false, false, false
	for end < len(s) {
		c := s[end]
		switch {
		case c >= '0' && c <= '9':
			seenDigit = true
		case (c == '-' || c == '+') && (end == 0 || s[end-1] == 'e' || s[end-1] == 'E'):
		case c == '.' && !seenDot && !seenE:
			seenDot = true
		case (c == 'e' || c == 'E') && seenDigit && !seenE:
			seenE = true
		default:
			goto done
		}
		end++
	}
done:
	f, err := strconv.ParseFloat(strings.TrimRight(s[:end], "eE+-"), 64)
	return f, err == nil && end == len(s)
}

func toFloat(v Value) (float64, bool) {
	switch x := v.(type) {
	case int64:
		return float64(x), true
	case uint64:
		return float64(x), true
	case float64:
		return x, true
	case Dec:
		f, err := strconv.ParseFloat(string(x), 64)
		return f, err == nil
	case string:
		f, _ := parseNumPrefix(x)
		return f, true
	case []byte:
		f, _ := parseNumPrefix(string(x))
		return f, true
	}
	return 0, false
}

// toInt converts to int64, rounding like MySQL.
func toInt(v Value) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case uint64:
		return int64(x), true
	case float64:
		return int64(math.Round(x)), true
	case Dec:
		r, ok := new(big.Rat).SetString(string(x))
		if !ok {
			return 0, false
		}
		f, _ := r.Float64()
		return int64(math.Round(f)), true
	case string:
		s := strings.TrimSpace(x)
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n, true
		}
		f, _ := parseNumPrefix(s)
		return int64(math.Round(f)), true
	case []byte:
		return toInt(string(x))
	}
	return 0, false
}

func isNumeric(v Value) bool {
	switch v.(type) {
	case int64, uint64, float64, Dec:
		return true
	}
	return false
}

func toRat(v Value) (*big.Rat, bool) {
	switch x := v.(type) {
	case int64:
		return new(big.Rat).SetInt64(x), true
	case uint64:
		return new(big.Rat).SetUint64(x), true
	case Dec:
		return new(big.Rat).SetString(string(x))
	case float64:
		if math.IsInf(x, 0) || math.IsNaN(x) {
			return nil, false
		}
		return new(big.Rat).SetFloat64(x), true
	case string:
		if r, ok := new(big.Rat).SetString(strings.TrimSpace(x)); ok {
			return r, true
		}
		f, _ := parseNumPrefix(x)
		return new(big.Rat).SetFloat64(f), true
	}
	return nil, false
}

// toText renders a value the way MySQL sends it in the text protocol.
func toText(v Value) string {
	switch x := v.(type) {
	case nil:
		return ""
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return formatFloat(x)
	case Dec:
		return string(x)
	case string:
		return x
	case []byte:
		return string(x)
	}
	return fmt.Sprint(v)
}

func formatFloat(f float64) string {
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// compareValues orders two non-NULL values like MySQL with a
// case-insensitive collation: numbers numerically, strings without case.
func compareValues(a, b Value) int {
	_, aStr := a.(string)
	_, bStr := b.(string)
	if ab, ok := a.([]byte); ok {
		a, aStr = string(ab), true
	}
	if bb, ok := b.([]byte); ok {
		b, bStr = string(bb), true
	}
	if aStr && bStr {
		return compareText(a.(string), b.(string))
	}
	// Exact integer compare keeps 64-bit IDs (Steam, Discord) exact.
	if ai, ok := a.(int64); ok {
		switch bx := b.(type) {
		case int64:
			return cmpInt(ai, bx)
		case uint64:
			if ai < 0 {
				return -1
			}
			return cmpUint(uint64(ai), bx)
		}
	}
	if au, ok := a.(uint64); ok {
		switch bx := b.(type) {
		case uint64:
			return cmpUint(au, bx)
		case int64:
			if bx < 0 {
				return 1
			}
			return cmpUint(au, uint64(bx))
		}
	}
	// A string compared with a whole number: compare exactly when the string is an integer.
	if aStr && isInteger(b) {
		if n, ok := parseIntExact(a.(string)); ok {
			return compareValues(n, b)
		}
	}
	if bStr && isInteger(a) {
		if n, ok := parseIntExact(b.(string)); ok {
			return compareValues(a, n)
		}
	}
	_, aDec := a.(Dec)
	_, bDec := b.(Dec)
	if aDec || bDec {
		ra, ok1 := toRat(a)
		rb, ok2 := toRat(b)
		if ok1 && ok2 {
			return ra.Cmp(rb)
		}
	}
	fa, _ := toFloat(a)
	fb, _ := toFloat(b)
	switch {
	case fa < fb:
		return -1
	case fa > fb:
		return 1
	}
	return 0
}

func isInteger(v Value) bool {
	switch v.(type) {
	case int64, uint64:
		return true
	}
	return false
}

func parseIntExact(s string) (Value, bool) {
	s = strings.TrimSpace(s)
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n, true
	}
	if n, err := strconv.ParseUint(s, 10, 64); err == nil {
		return n, true
	}
	return nil, false
}

func cmpInt(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func cmpUint(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// compareText compares like utf8mb4_general_ci: case-insensitive, and
// trailing spaces do not count.
func compareText(a, b string) int {
	a = strings.TrimRight(a, " ")
	b = strings.TrimRight(b, " ")
	if a == b {
		return 0
	}
	la, lb := strings.ToLower(a), strings.ToLower(b)
	return strings.Compare(la, lb)
}

// ---- documents <-> rows --------------------------------------------------------

// fromDoc turns a document field into a SQL value for column c (c may be nil
// or untyped for plain collections).
func fromDoc(v any, c *Column) Value {
	if v == nil {
		return nil
	}
	if c != nil && c.Type != "" {
		return coerceRead(v, c)
	}
	return fromDocUntyped(v)
}

func fromDocUntyped(v any) Value {
	switch x := v.(type) {
	case nil:
		return nil
	case json.Number:
		s := string(x)
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
		if n, err := strconv.ParseUint(s, 10, 64); err == nil {
			return n
		}
		if strings.ContainsAny(s, "eE") {
			f, _ := strconv.ParseFloat(s, 64)
			return f
		}
		return Dec(s)
	case float64:
		return x
	case string:
		return x
	case bool:
		return boolVal(x)
	case map[string]any, []any:
		return jsonText(x)
	}
	return fmt.Sprint(v)
}

func jsonText(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimRight(buf.String(), "\n")
}

// coerceRead converts a stored field to the column's type for output.
func coerceRead(v any, c *Column) Value {
	u := fromDocUntyped(v)
	if u == nil {
		return nil
	}
	switch {
	case c.isInt() || c.Type == "BIT":
		if c.Unsigned {
			if n, ok := u.(uint64); ok {
				return n
			}
		}
		if n, ok := toInt(u); ok {
			if c.Unsigned && n >= 0 {
				return uint64(n)
			}
			return n
		}
	case c.Type == "DECIMAL":
		return toDec(u, c.Scale)
	case c.Type == "FLOAT" || c.Type == "DOUBLE":
		f, _ := toFloat(u)
		return f
	case c.isBinary():
		if s, ok := v.(string); ok {
			if b, err := base64.StdEncoding.DecodeString(s); err == nil {
				return b
			}
			return []byte(s)
		}
		return []byte(toText(u))
	default:
		return toText(u)
	}
	return u
}

// toDec formats a number with a fixed number of decimals.
func toDec(v Value, scale int) Value {
	r, ok := toRat(v)
	if !ok {
		return Dec("0")
	}
	return Dec(r.FloatString(scale))
}

// coerceWrite converts a value to the column's type before it is stored, the
// way MySQL does on INSERT and UPDATE. It reports an error for values that
// cannot fit, like text in an INT column.
func coerceWrite(v Value, c *Column) (Value, error) {
	if v == nil {
		return nil, nil
	}
	if c == nil || c.Type == "" {
		return v, nil
	}
	switch {
	case c.isInt() || c.Type == "BIT":
		if s, ok := v.(string); ok {
			s = strings.TrimSpace(s)
			if n, ok := parseIntExact(s); ok {
				v = n
			} else if f, whole := parseNumPrefix(s); whole {
				v = f
			} else if s == "" {
				return nil, fmt.Errorf("Incorrect integer value: '%s' for column '%s'", s, c.Name)
			} else {
				return nil, fmt.Errorf("Incorrect integer value: '%s' for column '%s'", s, c.Name)
			}
		}
		if u, ok := v.(uint64); ok {
			return u, nil
		}
		n, ok := toInt(v)
		if !ok {
			return nil, fmt.Errorf("Incorrect integer value for column '%s'", c.Name)
		}
		return n, nil
	case c.Type == "DECIMAL":
		if s, ok := v.(string); ok {
			if _, whole := parseNumPrefix(s); !whole {
				return nil, fmt.Errorf("Incorrect decimal value: '%s' for column '%s'", s, c.Name)
			}
		}
		return toDec(v, c.Scale), nil
	case c.Type == "FLOAT" || c.Type == "DOUBLE":
		f, _ := toFloat(v)
		return f, nil
	case c.Type == "DATETIME" || c.Type == "TIMESTAMP":
		return normDateTime(toText(v)), nil
	case c.Type == "DATE":
		s := normDateTime(toText(v))
		if len(s) >= 10 {
			s = s[:10]
		}
		return s, nil
	case c.isBinary():
		if b, ok := v.([]byte); ok {
			return b, nil
		}
		return []byte(toText(v)), nil
	case c.Type == "JSON":
		s := toText(v)
		if !json.Valid([]byte(s)) {
			return nil, fmt.Errorf("Invalid JSON text for column '%s'", c.Name)
		}
		return s, nil
	case c.isText():
		if b, ok := v.([]byte); ok {
			return string(b), nil
		}
		return toText(v), nil
	}
	return v, nil
}

// normDateTime accepts "2026-01-02 03:04:05", "2026-01-02T03:04:05.123Z",
// unix numbers and dates, and returns MySQL's DATETIME text.
func normDateTime(s string) string {
	s = strings.TrimSpace(s)
	for _, layout := range []string{dateTimeFmt, "2006-01-02 15:04:05.999999", time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02T15:04:05.999999", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			if layout == time.RFC3339Nano {
				t = t.Local()
			}
			return t.Format(dateTimeFmt)
		}
	}
	return s
}

// toDoc turns a SQL value into a document field for column c.
func toDoc(v Value, c *Column) any {
	switch x := v.(type) {
	case nil:
		return nil
	case int64:
		return json.Number(strconv.FormatInt(x, 10))
	case uint64:
		return json.Number(strconv.FormatUint(x, 10))
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return nil
		}
		return json.Number(strconv.FormatFloat(x, 'g', -1, 64))
	case Dec:
		return json.Number(string(x))
	case []byte:
		return base64.StdEncoding.EncodeToString(x)
	case string:
		// Text that holds a JSON object or array is stored as a real object,
		// the same as the importer does, so the document API sees structure.
		if c == nil || c.Type == "" || c.isText() {
			if obj, ok := maybeJSON(x); ok {
				return obj
			}
		}
		return x
	}
	return v
}

func maybeJSON(s string) (any, bool) {
	t := strings.TrimSpace(s)
	if len(t) < 2 || !((t[0] == '{' && t[len(t)-1] == '}') || (t[0] == '[' && t[len(t)-1] == ']')) {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(t))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil || dec.More() {
		return nil, false
	}
	return v, true
}

// idText is the document _id for a primary key value.
func idText(v Value) string {
	switch x := v.(type) {
	case float64:
		if x == math.Trunc(x) {
			return strconv.FormatInt(int64(x), 10)
		}
	case []byte:
		return string(x)
	}
	return toText(v)
}
