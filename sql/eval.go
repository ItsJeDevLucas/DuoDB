package sql

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	mrand "math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// boundRow is one table's current row while evaluating.
type boundRow struct {
	alias string // lower-case alias or table name
	table *Table
	vals  []Value        // nil row = all NULL (outer join miss)
	id    string         // document _id, for UPDATE and DELETE
	doc   map[string]any // the stored document, so UPDATE keeps fields outside the table
}

type scope struct {
	rows  []*boundRow
	outer *scope           // for correlated subqueries
	out   map[string]Value // select aliases, for HAVING and ORDER BY
}

// evaluator holds what an expression can see.
type evaluator struct {
	run    *run
	group  []*scope         // rows of the current group, for aggregates
	values map[string]Value // VALUES(col) in ON DUPLICATE KEY UPDATE
}

var errNullAgg = fmt.Errorf("aggregate outside a query")

func (e *evaluator) eval(x Expr, sc *scope) (Value, error) {
	switch n := x.(type) {
	case *Lit:
		return n.V, nil
	case *Param:
		if n.N >= len(e.run.args) {
			return nil, fmt.Errorf("Incorrect arguments: query has %d placeholders but %d values were given", n.N+1, len(e.run.args))
		}
		return e.run.args[n.N], nil
	case *Col:
		return e.column(n, sc)
	case *Var:
		return e.run.sess.variable(n.Name), nil
	case *Default:
		return nil, nil
	case *ValuesRef:
		if e.values != nil {
			for k, v := range e.values {
				if strings.EqualFold(k, n.Name) {
					return v, nil
				}
			}
		}
		return nil, nil
	case *Unary:
		v, err := e.eval(n.X, sc)
		if err != nil || v == nil {
			return nil, err
		}
		switch n.Op {
		case "NOT":
			b, _ := truthy(v)
			return boolVal(!b), nil
		case "TRUTH":
			b, _ := truthy(v)
			return boolVal(b), nil
		case "-":
			return negate(v), nil
		case "~":
			i, _ := toInt(v)
			return uint64(^i), nil
		}
	case *Binary:
		return e.binary(n, sc)
	case *IsNull:
		v, err := e.eval(n.X, sc)
		if err != nil {
			return nil, err
		}
		return boolVal((v == nil) != n.Not), nil
	case *Between:
		v, err := e.eval(n.X, sc)
		if err != nil {
			return nil, err
		}
		lo, err := e.eval(n.Lo, sc)
		if err != nil {
			return nil, err
		}
		hi, err := e.eval(n.Hi, sc)
		if err != nil {
			return nil, err
		}
		if v == nil || lo == nil || hi == nil {
			return nil, nil
		}
		in := compareValues(v, lo) >= 0 && compareValues(v, hi) <= 0
		return boolVal(in != n.Not), nil
	case *InExpr:
		return e.in(n, sc)
	case *Like:
		v, err := e.eval(n.X, sc)
		if err != nil {
			return nil, err
		}
		pat, err := e.eval(n.Pat, sc)
		if err != nil {
			return nil, err
		}
		if v == nil || pat == nil {
			return nil, nil
		}
		return boolVal(likeMatch(toText(v), toText(pat)) != n.Not), nil
	case *Case:
		var op Value
		if n.Operand != nil {
			var err error
			if op, err = e.eval(n.Operand, sc); err != nil {
				return nil, err
			}
		}
		for _, w := range n.Whens {
			c, err := e.eval(w.Cond, sc)
			if err != nil {
				return nil, err
			}
			hit := false
			if n.Operand != nil {
				hit = op != nil && c != nil && compareValues(op, c) == 0
			} else {
				hit, _ = truthy(c)
			}
			if hit {
				return e.eval(w.Then, sc)
			}
		}
		if n.Else != nil {
			return e.eval(n.Else, sc)
		}
		return nil, nil
	case *SubQuery:
		res, err := e.run.subquery(n.Sel, sc)
		if err != nil {
			return nil, err
		}
		if len(res.Rows) == 0 {
			return nil, nil
		}
		if len(res.Rows) > 1 {
			return nil, fmt.Errorf("Subquery returns more than 1 row")
		}
		if len(res.Rows[0]) != 1 {
			return nil, fmt.Errorf("Operand should contain 1 column(s)")
		}
		return res.Rows[0][0], nil
	case *Exists:
		res, err := e.run.subquery(n.Sel, sc)
		if err != nil {
			return nil, err
		}
		return boolVal((len(res.Rows) > 0) != n.Not), nil
	case *Func:
		return e.call(n, sc)
	}
	return nil, fmt.Errorf("cannot evaluate %T", x)
}

func negate(v Value) Value {
	switch x := v.(type) {
	case int64:
		return -x
	case uint64:
		return -int64(x)
	case float64:
		return -x
	case Dec:
		if strings.HasPrefix(string(x), "-") {
			return Dec(x[1:])
		}
		return Dec("-" + string(x))
	}
	f, _ := toFloat(v)
	return -f
}

func (e *evaluator) column(c *Col, sc *scope) (Value, error) {
	for s := sc; s != nil; s = s.outer {
		if c.Table == "" && s.out != nil {
			// select aliases win in HAVING / ORDER BY only when no table column matches
			if v, ok, err := lookupCol(c, s); ok || err != nil {
				return v, err
			}
			for k, v := range s.out {
				if strings.EqualFold(k, c.Name) {
					return v, nil
				}
			}
			continue
		}
		if v, ok, err := lookupCol(c, s); ok || err != nil {
			return v, err
		}
	}
	if c.Table != "" {
		return nil, fmt.Errorf("Unknown column '%s.%s' in 'field list'", c.Table, c.Name)
	}
	return nil, fmt.Errorf("Unknown column '%s' in 'field list'", c.Name)
}

func lookupCol(c *Col, s *scope) (Value, bool, error) {
	for _, r := range s.rows {
		if c.Table != "" && !strings.EqualFold(r.alias, c.Table) {
			continue
		}
		i, _ := r.table.col(c.Name)
		if i < 0 {
			if r.table.inferred {
				if c.Table != "" {
					return nil, true, nil // missing field in a plain collection is NULL
				}
				continue
			}
			if c.Table != "" {
				return nil, false, fmt.Errorf("Unknown column '%s.%s' in 'field list'", c.Table, c.Name)
			}
			continue
		}
		if i >= len(r.vals) {
			return nil, true, nil // NULL row, or a column added after the row was read
		}
		return r.vals[i], true, nil
	}
	// A field that no document of a plain collection has yet is NULL.
	if c.Table == "" && len(s.rows) == 1 && s.rows[0].table.inferred {
		return nil, true, nil
	}
	return nil, false, nil
}

func (e *evaluator) binary(n *Binary, sc *scope) (Value, error) {
	switch n.Op {
	case "AND":
		l, err := e.eval(n.L, sc)
		if err != nil {
			return nil, err
		}
		lb, lok := truthy(l)
		if lok && !lb {
			return int64(0), nil
		}
		r, err := e.eval(n.R, sc)
		if err != nil {
			return nil, err
		}
		rb, rok := truthy(r)
		if rok && !rb {
			return int64(0), nil
		}
		if !lok || !rok {
			return nil, nil
		}
		return int64(1), nil
	case "OR":
		l, err := e.eval(n.L, sc)
		if err != nil {
			return nil, err
		}
		lb, lok := truthy(l)
		if lok && lb {
			return int64(1), nil
		}
		r, err := e.eval(n.R, sc)
		if err != nil {
			return nil, err
		}
		rb, rok := truthy(r)
		if rok && rb {
			return int64(1), nil
		}
		if !lok || !rok {
			return nil, nil
		}
		return int64(0), nil
	}
	l, err := e.eval(n.L, sc)
	if err != nil {
		return nil, err
	}
	r, err := e.eval(n.R, sc)
	if err != nil {
		return nil, err
	}
	if n.Op == "<=>" {
		if l == nil || r == nil {
			return boolVal(l == nil && r == nil), nil
		}
		return boolVal(compareValues(l, r) == 0), nil
	}
	if l == nil || r == nil {
		return nil, nil
	}
	switch n.Op {
	case "=":
		return boolVal(compareValues(l, r) == 0), nil
	case "<>":
		return boolVal(compareValues(l, r) != 0), nil
	case "<":
		return boolVal(compareValues(l, r) < 0), nil
	case "<=":
		return boolVal(compareValues(l, r) <= 0), nil
	case ">":
		return boolVal(compareValues(l, r) > 0), nil
	case ">=":
		return boolVal(compareValues(l, r) >= 0), nil
	case "XOR":
		a, _ := truthy(l)
		b, _ := truthy(r)
		return boolVal(a != b), nil
	case "+", "-", "*", "/", "%", "DIV":
		return arith(n.Op, l, r), nil
	case "|", "&", "^", "<<", ">>":
		a, _ := toInt(l)
		b, _ := toInt(r)
		ua, ub := uint64(a), uint64(b)
		switch n.Op {
		case "|":
			return ua | ub, nil
		case "&":
			return ua & ub, nil
		case "^":
			return ua ^ ub, nil
		case "<<":
			return ua << ub, nil
		case ">>":
			return ua >> ub, nil
		}
	}
	return nil, fmt.Errorf("unknown operator %s", n.Op)
}

func arith(op string, l, r Value) Value {
	// Integer math when both are whole numbers.
	li, lInt := l.(int64)
	ri, rInt := r.(int64)
	if s, ok := l.(string); ok {
		if n, ok := parseIntExact(s); ok {
			if v, ok := n.(int64); ok {
				li, lInt = v, true
			}
		}
	}
	if s, ok := r.(string); ok {
		if n, ok := parseIntExact(s); ok {
			if v, ok := n.(int64); ok {
				ri, rInt = v, true
			}
		}
	}
	if lu, ok := l.(uint64); ok && lu <= math.MaxInt64 {
		li, lInt = int64(lu), true
	}
	if ru, ok := r.(uint64); ok && ru <= math.MaxInt64 {
		ri, rInt = int64(ru), true
	}
	if lInt && rInt {
		switch op {
		case "+":
			if s := li + ri; (s > li) == (ri > 0) {
				return s
			}
		case "-":
			if s := li - ri; (s < li) == (ri > 0) {
				return s
			}
		case "*":
			if li == 0 || ri == 0 {
				return int64(0)
			}
			if s := li * ri; s/ri == li {
				return s
			}
		case "DIV":
			if ri == 0 {
				return nil
			}
			return li / ri
		case "%":
			if ri == 0 {
				return nil
			}
			return li % ri
		}
	}
	_, lf := l.(float64)
	_, rf := r.(float64)
	if !lf && !rf {
		// exact decimal math
		a, ok1 := toRat(l)
		b, ok2 := toRat(r)
		if ok1 && ok2 {
			var out big.Rat
			switch op {
			case "+":
				out.Add(a, b)
			case "-":
				out.Sub(a, b)
			case "*":
				out.Mul(a, b)
			case "/":
				if b.Sign() == 0 {
					return nil
				}
				out.Quo(a, b)
				return Dec(trimDec(out.FloatString(decScale(l, r) + 4)))
			case "DIV":
				if b.Sign() == 0 {
					return nil
				}
				out.Quo(a, b)
				f, _ := out.Float64()
				return int64(math.Trunc(f))
			case "%":
				if b.Sign() == 0 {
					return nil
				}
				fa, _ := a.Float64()
				fb, _ := b.Float64()
				return math.Mod(fa, fb)
			}
			if out.IsInt() {
				if out.Num().IsInt64() {
					if _, ld := l.(Dec); !ld {
						if _, rd := r.(Dec); !rd {
							return out.Num().Int64()
						}
					}
				}
			}
			return Dec(out.FloatString(decScale(l, r)))
		}
	}
	a, _ := toFloat(l)
	b, _ := toFloat(r)
	switch op {
	case "+":
		return a + b
	case "-":
		return a - b
	case "*":
		return a * b
	case "/":
		if b == 0 {
			return nil
		}
		return a / b
	case "DIV":
		if b == 0 {
			return nil
		}
		return int64(math.Trunc(a / b))
	case "%":
		if b == 0 {
			return nil
		}
		return math.Mod(a, b)
	}
	return nil
}

func decScale(vals ...Value) int {
	s := 0
	for _, v := range vals {
		var t string
		switch x := v.(type) {
		case Dec:
			t = string(x)
		case string:
			t = x
		default:
			continue
		}
		if i := strings.IndexByte(t, '.'); i >= 0 && len(t)-i-1 > s {
			s = len(t) - i - 1
		}
	}
	return s
}

func trimDec(s string) string {
	if strings.IndexByte(s, '.') < 0 {
		return s
	}
	s = strings.TrimRight(s, "0")
	return strings.TrimSuffix(s, ".")
}

func (e *evaluator) in(n *InExpr, sc *scope) (Value, error) {
	v, err := e.eval(n.X, sc)
	if err != nil {
		return nil, err
	}
	var list []Value
	if n.Sub != nil {
		res, err := e.run.subquery(n.Sub, sc)
		if err != nil {
			return nil, err
		}
		for _, r := range res.Rows {
			if len(r) != 1 {
				return nil, fmt.Errorf("Operand should contain 1 column(s)")
			}
			list = append(list, r[0])
		}
	} else {
		for _, x := range n.List {
			lv, err := e.eval(x, sc)
			if err != nil {
				return nil, err
			}
			list = append(list, lv)
		}
	}
	if v == nil {
		return nil, nil
	}
	sawNull := false
	for _, lv := range list {
		if lv == nil {
			sawNull = true
			continue
		}
		if compareValues(v, lv) == 0 {
			return boolVal(!n.Not), nil
		}
	}
	if sawNull {
		return nil, nil
	}
	return boolVal(n.Not), nil
}

// likeMatch matches with % and _, case-insensitively; \% and \_ are literal.
func likeMatch(s, pat string) bool {
	s = strings.ToLower(s)
	pat = strings.ToLower(pat)
	var rx strings.Builder
	rx.WriteString("(?s)^")
	for i := 0; i < len(pat); i++ {
		c := pat[i]
		switch c {
		case '\\':
			if i+1 < len(pat) {
				i++
				rx.WriteString(regexp.QuoteMeta(string(pat[i])))
			} else {
				rx.WriteString(`\\`)
			}
		case '%':
			rx.WriteString(".*")
		case '_':
			rx.WriteString(".")
		default:
			r, size := utf8.DecodeRuneInString(pat[i:])
			rx.WriteString(regexp.QuoteMeta(string(r)))
			i += size - 1
		}
	}
	rx.WriteString("$")
	re, err := likeCache(rx.String())
	if err != nil {
		return false
	}
	return re.MatchString(s)
}

var likeRx = map[string]*regexp.Regexp{}

func likeCache(p string) (*regexp.Regexp, error) {
	likeMu.Lock()
	defer likeMu.Unlock()
	if re, ok := likeRx[p]; ok {
		return re, nil
	}
	re, err := regexp.Compile(p)
	if err != nil {
		return nil, err
	}
	if len(likeRx) > 500 {
		likeRx = map[string]*regexp.Regexp{}
	}
	likeRx[p] = re
	return re, nil
}

// ---- functions --------------------------------------------------------------------

var aggregates = map[string]bool{"COUNT": true, "SUM": true, "AVG": true, "MIN": true, "MAX": true, "GROUP_CONCAT": true, "BIT_AND": true, "BIT_OR": true, "BIT_XOR": true, "STD": true, "STDDEV": true, "VARIANCE": true, "JSON_ARRAYAGG": true}

func hasAggregate(x Expr) bool {
	found := false
	walk(x, func(n Expr) bool {
		if f, ok := n.(*Func); ok && aggregates[f.Name] {
			found = true
		}
		_, sub := n.(*SubQuery)
		return !found && !sub
	})
	return found
}

func walk(x Expr, fn func(Expr) bool) {
	if x == nil || !fn(x) {
		return
	}
	switch n := x.(type) {
	case *Unary:
		walk(n.X, fn)
	case *Binary:
		walk(n.L, fn)
		walk(n.R, fn)
	case *Func:
		for _, a := range n.Args {
			walk(a, fn)
		}
	case *InExpr:
		walk(n.X, fn)
		for _, a := range n.List {
			walk(a, fn)
		}
	case *Between:
		walk(n.X, fn)
		walk(n.Lo, fn)
		walk(n.Hi, fn)
	case *IsNull:
		walk(n.X, fn)
	case *Like:
		walk(n.X, fn)
		walk(n.Pat, fn)
	case *Case:
		walk(n.Operand, fn)
		for _, w := range n.Whens {
			walk(w.Cond, fn)
			walk(w.Then, fn)
		}
		walk(n.Else, fn)
	}
}

func (e *evaluator) aggregate(f *Func, sc *scope) (Value, error) {
	if e.group == nil {
		// aggregate over the single current row (e.g. in a WHERE): not allowed
		return nil, fmt.Errorf("Invalid use of group function")
	}
	inner := &evaluator{run: e.run}
	var vals []Value
	seen := map[string]bool{}
	args := f.Args
	if f.Name == "GROUP_CONCAT" && len(args) > 0 {
		args = args[1:]
	}
	for _, row := range e.group {
		if f.Star {
			vals = append(vals, int64(1))
			continue
		}
		var v Value
		if len(args) == 1 {
			x, err := inner.eval(args[0], row)
			if err != nil {
				return nil, err
			}
			v = x
		} else { // GROUP_CONCAT(a, b) and COUNT(DISTINCT a, b)
			var parts []string
			null := false
			for _, a := range args {
				x, err := inner.eval(a, row)
				if err != nil {
					return nil, err
				}
				if x == nil {
					null = true
				}
				parts = append(parts, toText(x))
			}
			if !null {
				v = strings.Join(parts, "")
			}
		}
		if v == nil {
			continue
		}
		if f.Distinct {
			k := strings.ToLower(toText(v))
			if seen[k] {
				continue
			}
			seen[k] = true
		}
		vals = append(vals, v)
	}
	switch f.Name {
	case "COUNT":
		return int64(len(vals)), nil
	case "SUM", "AVG":
		if len(vals) == 0 {
			return nil, nil
		}
		var acc Value = int64(0)
		for _, v := range vals {
			acc = arith("+", acc, v)
		}
		if f.Name == "AVG" {
			r, _ := toRat(acc)
			r.Quo(r, new(big.Rat).SetInt64(int64(len(vals))))
			return Dec(r.FloatString(decScale(acc) + 4)), nil
		}
		if s, ok := acc.(int64); ok {
			return Dec(strconv.FormatInt(s, 10)), nil
		}
		return acc, nil
	case "MIN", "MAX":
		if len(vals) == 0 {
			return nil, nil
		}
		best := vals[0]
		for _, v := range vals[1:] {
			c := compareValues(v, best)
			if (f.Name == "MIN" && c < 0) || (f.Name == "MAX" && c > 0) {
				best = v
			}
		}
		return best, nil
	case "GROUP_CONCAT":
		if len(vals) == 0 {
			return nil, nil
		}
		sep, _ := inner.eval(f.Args[0], nil)
		parts := make([]string, len(vals))
		for i, v := range vals {
			parts[i] = toText(v)
		}
		return strings.Join(parts, toText(sep)), nil
	case "JSON_ARRAYAGG":
		arr := make([]any, len(vals))
		for i, v := range vals {
			arr[i] = jsonValue(v)
		}
		return jsonText(arr), nil
	case "BIT_AND", "BIT_OR", "BIT_XOR":
		var acc uint64
		if f.Name == "BIT_AND" {
			acc = math.MaxUint64
		}
		for _, v := range vals {
			n, _ := toInt(v)
			switch f.Name {
			case "BIT_AND":
				acc &= uint64(n)
			case "BIT_OR":
				acc |= uint64(n)
			default:
				acc ^= uint64(n)
			}
		}
		return acc, nil
	case "STD", "STDDEV", "VARIANCE":
		if len(vals) == 0 {
			return nil, nil
		}
		var sum, sq float64
		for _, v := range vals {
			x, _ := toFloat(v)
			sum += x
			sq += x * x
		}
		n := float64(len(vals))
		variance := sq/n - (sum/n)*(sum/n)
		if f.Name == "VARIANCE" {
			return variance, nil
		}
		return math.Sqrt(variance), nil
	}
	return nil, fmt.Errorf("unknown aggregate %s", f.Name)
}

func (e *evaluator) call(f *Func, sc *scope) (Value, error) {
	if aggregates[f.Name] {
		return e.aggregate(f, sc)
	}
	// lazily evaluated functions
	switch f.Name {
	case "IF":
		if len(f.Args) != 3 {
			return nil, argErr(f)
		}
		c, err := e.eval(f.Args[0], sc)
		if err != nil {
			return nil, err
		}
		if b, _ := truthy(c); b {
			return e.eval(f.Args[1], sc)
		}
		return e.eval(f.Args[2], sc)
	case "COALESCE", "IFNULL", "NVL":
		for _, a := range f.Args {
			v, err := e.eval(a, sc)
			if err != nil || v != nil {
				return v, err
			}
		}
		return nil, nil
	}
	args := make([]Value, len(f.Args))
	for i, a := range f.Args {
		v, err := e.eval(a, sc)
		if err != nil {
			return nil, err
		}
		args[i] = v
	}
	return e.run.sess.callFunc(f, args)
}

func argErr(f *Func) error {
	return fmt.Errorf("Incorrect parameter count in the call to native function '%s'", f.Name)
}

func anyNull(args []Value) bool {
	for _, a := range args {
		if a == nil {
			return true
		}
	}
	return false
}

func need(f *Func, args []Value, min, max int) error {
	if len(args) < min || (max >= 0 && len(args) > max) {
		return argErr(f)
	}
	return nil
}

func (s *Session) callFunc(f *Func, a []Value) (Value, error) {
	now := s.now()
	switch f.Name {
	// ---- information
	case "VERSION":
		return ServerVersion, nil
	case "DATABASE", "SCHEMA":
		if s.DB == "" {
			return nil, nil
		}
		return s.DB, nil
	case "USER", "CURRENT_USER", "SESSION_USER", "SYSTEM_USER":
		return s.User + "@localhost", nil
	case "CONNECTION_ID":
		return int64(s.ID), nil
	case "LAST_INSERT_ID":
		if len(a) == 1 {
			n, _ := toInt(a[0])
			s.LastInsertID = uint64(n)
			return n, nil
		}
		return s.LastInsertID, nil
	case "ROW_COUNT":
		return s.rowCount, nil
	case "FOUND_ROWS":
		return s.foundRows, nil
	case "UUID":
		var b [16]byte
		_, _ = rand.Read(b[:])
		b[6] = b[6]&0x0f | 0x40
		b[8] = b[8]&0x3f | 0x80
		h := hex.EncodeToString(b[:])
		return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
	case "UUID_SHORT":
		return mrand.Uint64() >> 1, nil
	case "SLEEP":
		return int64(0), nil
	case "BENCHMARK":
		return int64(0), nil

	// ---- control
	case "NULLIF":
		if err := need(f, a, 2, 2); err != nil {
			return nil, err
		}
		if a[0] != nil && a[1] != nil && compareValues(a[0], a[1]) == 0 {
			return nil, nil
		}
		return a[0], nil
	case "ISNULL":
		if err := need(f, a, 1, 1); err != nil {
			return nil, err
		}
		return boolVal(a[0] == nil), nil
	case "GREATEST", "LEAST":
		if len(a) < 2 {
			return nil, argErr(f)
		}
		if anyNull(a) {
			return nil, nil
		}
		best := a[0]
		for _, v := range a[1:] {
			c := compareValues(v, best)
			if (f.Name == "GREATEST" && c > 0) || (f.Name == "LEAST" && c < 0) {
				best = v
			}
		}
		return best, nil
	case "CAST":
		return castValue(a[0], toText(a[1]), int(mustInt(a[2]))), nil
	case "REGEXP_LIKE":
		if anyNull(a) {
			return nil, nil
		}
		re, err := regexp.Compile("(?i)" + toText(a[1]))
		if err != nil {
			return nil, fmt.Errorf("Got error '%s' from regexp", err)
		}
		return boolVal(re.MatchString(toText(a[0]))), nil
	case "REGEXP_REPLACE":
		if err := need(f, a, 3, -1); err != nil || anyNull(a) {
			return nil, err
		}
		re, err := regexp.Compile(toText(a[1]))
		if err != nil {
			return nil, err
		}
		return re.ReplaceAllString(toText(a[0]), toText(a[2])), nil

	// ---- strings
	case "CONCAT":
		if anyNull(a) {
			return nil, nil
		}
		var b strings.Builder
		for _, v := range a {
			b.WriteString(toText(v))
		}
		return b.String(), nil
	case "CONCAT_WS":
		if len(a) < 1 || a[0] == nil {
			return nil, nil
		}
		var parts []string
		for _, v := range a[1:] {
			if v != nil {
				parts = append(parts, toText(v))
			}
		}
		return strings.Join(parts, toText(a[0])), nil
	case "LOWER", "LCASE":
		if err := need(f, a, 1, 1); err != nil || a[0] == nil {
			return nil, err
		}
		return strings.ToLower(toText(a[0])), nil
	case "UPPER", "UCASE":
		if err := need(f, a, 1, 1); err != nil || a[0] == nil {
			return nil, err
		}
		return strings.ToUpper(toText(a[0])), nil
	case "LENGTH", "OCTET_LENGTH":
		if err := need(f, a, 1, 1); err != nil || a[0] == nil {
			return nil, err
		}
		return int64(len(toText(a[0]))), nil
	case "CHAR_LENGTH", "CHARACTER_LENGTH":
		if err := need(f, a, 1, 1); err != nil || a[0] == nil {
			return nil, err
		}
		return int64(utf8.RuneCountInString(toText(a[0]))), nil
	case "SUBSTRING", "SUBSTR", "MID":
		if err := need(f, a, 2, 3); err != nil || anyNull(a) {
			return nil, err
		}
		r := []rune(toText(a[0]))
		pos := int(mustInt(a[1]))
		if pos < 0 {
			pos = len(r) + pos + 1
		}
		if pos < 1 || pos > len(r) {
			return "", nil
		}
		end := len(r)
		if len(a) == 3 {
			n := int(mustInt(a[2]))
			if n < 1 {
				return "", nil
			}
			if pos-1+n < end {
				end = pos - 1 + n
			}
		}
		return string(r[pos-1 : end]), nil
	case "LEFT", "RIGHT":
		if err := need(f, a, 2, 2); err != nil || anyNull(a) {
			return nil, err
		}
		r := []rune(toText(a[0]))
		n := int(mustInt(a[1]))
		if n < 0 {
			n = 0
		}
		if n > len(r) {
			n = len(r)
		}
		if f.Name == "LEFT" {
			return string(r[:n]), nil
		}
		return string(r[len(r)-n:]), nil
	case "REPLACE":
		if err := need(f, a, 3, 3); err != nil || anyNull(a) {
			return nil, err
		}
		return strings.ReplaceAll(toText(a[0]), toText(a[1]), toText(a[2])), nil
	case "TRIM", "LTRIM", "RTRIM":
		if len(a) == 0 || a[0] == nil {
			return nil, nil
		}
		s := toText(a[0])
		mode := "BOTH"
		if f.Name == "LTRIM" {
			mode = "LEADING"
		} else if f.Name == "RTRIM" {
			mode = "TRAILING"
		} else if len(a) > 1 {
			mode = toText(a[1])
		}
		cut := " "
		if len(a) > 2 && a[2] != nil {
			cut = toText(a[2])
		}
		if cut == "" {
			return s, nil
		}
		if mode == "BOTH" || mode == "LEADING" {
			for strings.HasPrefix(s, cut) {
				s = s[len(cut):]
			}
		}
		if mode == "BOTH" || mode == "TRAILING" {
			for strings.HasSuffix(s, cut) {
				s = s[:len(s)-len(cut)]
			}
		}
		return s, nil
	case "LPAD", "RPAD":
		if err := need(f, a, 3, 3); err != nil || anyNull(a) {
			return nil, err
		}
		r := []rune(toText(a[0]))
		n := int(mustInt(a[1]))
		pad := []rune(toText(a[2]))
		if n <= len(r) {
			return string(r[:max(n, 0)]), nil
		}
		if len(pad) == 0 {
			return nil, nil
		}
		var fill []rune
		for len(fill) < n-len(r) {
			fill = append(fill, pad...)
		}
		fill = fill[:n-len(r)]
		if f.Name == "LPAD" {
			return string(fill) + string(r), nil
		}
		return string(r) + string(fill), nil
	case "REVERSE":
		if a[0] == nil {
			return nil, nil
		}
		r := []rune(toText(a[0]))
		for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
			r[i], r[j] = r[j], r[i]
		}
		return string(r), nil
	case "REPEAT":
		if anyNull(a) {
			return nil, nil
		}
		n := int(mustInt(a[1]))
		if n < 0 {
			n = 0
		}
		if n*len(toText(a[0])) > 1<<24 {
			return nil, fmt.Errorf("result of REPEAT() is too large")
		}
		return strings.Repeat(toText(a[0]), n), nil
	case "SPACE":
		n := int(mustInt(a[0]))
		if n < 0 || n > 1<<20 {
			n = 0
		}
		return strings.Repeat(" ", n), nil
	case "LOCATE", "INSTR", "POSITION":
		if anyNull(a) || len(a) < 2 {
			return nil, nil
		}
		hay, sub := toText(a[1]), toText(a[0])
		if f.Name == "INSTR" {
			hay, sub = toText(a[0]), toText(a[1])
		}
		start := 0
		if len(a) == 3 {
			start = int(mustInt(a[2])) - 1
		}
		hr := []rune(strings.ToLower(hay))
		if start < 0 || start > len(hr) {
			return int64(0), nil
		}
		i := strings.Index(string(hr[start:]), strings.ToLower(sub))
		if i < 0 {
			return int64(0), nil
		}
		return int64(utf8.RuneCountInString(string(hr[start:])[:i]) + start + 1), nil
	case "FIND_IN_SET":
		if anyNull(a) {
			return nil, nil
		}
		for i, p := range strings.Split(toText(a[1]), ",") {
			if strings.EqualFold(p, toText(a[0])) {
				return int64(i + 1), nil
			}
		}
		return int64(0), nil
	case "FIELD":
		if len(a) < 2 || a[0] == nil {
			return int64(0), nil
		}
		for i, v := range a[1:] {
			if v != nil && compareValues(a[0], v) == 0 {
				return int64(i + 1), nil
			}
		}
		return int64(0), nil
	case "ELT":
		n := int(mustInt(a[0]))
		if n < 1 || n >= len(a) {
			return nil, nil
		}
		return a[n], nil
	case "HEX":
		if a[0] == nil {
			return nil, nil
		}
		if n, ok := a[0].(int64); ok {
			return strings.ToUpper(strconv.FormatInt(n, 16)), nil
		}
		return strings.ToUpper(hex.EncodeToString([]byte(toText(a[0])))), nil
	case "UNHEX":
		if a[0] == nil {
			return nil, nil
		}
		b, err := hex.DecodeString(toText(a[0]))
		if err != nil {
			return nil, nil
		}
		return b, nil
	case "MD5":
		if a[0] == nil {
			return nil, nil
		}
		h := md5.Sum([]byte(toText(a[0])))
		return hex.EncodeToString(h[:]), nil
	case "SHA1", "SHA":
		if a[0] == nil {
			return nil, nil
		}
		h := sha1.Sum([]byte(toText(a[0])))
		return hex.EncodeToString(h[:]), nil
	case "SHA2":
		if anyNull(a) || len(a) != 2 {
			return nil, nil
		}
		in := []byte(toText(a[0]))
		switch mustInt(a[1]) {
		case 0, 256:
			h := sha256.Sum256(in)
			return hex.EncodeToString(h[:]), nil
		case 224:
			h := sha256.Sum224(in)
			return hex.EncodeToString(h[:]), nil
		case 384:
			h := sha512.Sum384(in)
			return hex.EncodeToString(h[:]), nil
		case 512:
			h := sha512.Sum512(in)
			return hex.EncodeToString(h[:]), nil
		}
		return nil, nil
	case "ASCII", "ORD":
		if a[0] == nil {
			return nil, nil
		}
		s := toText(a[0])
		if s == "" {
			return int64(0), nil
		}
		return int64(s[0]), nil
	case "CHAR":
		var b []byte
		for _, v := range a {
			if v != nil {
				b = append(b, byte(mustInt(v)))
			}
		}
		return string(b), nil
	case "QUOTE":
		if a[0] == nil {
			return "NULL", nil
		}
		return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(toText(a[0])) + "'", nil
	case "FORMAT":
		if len(a) < 2 || anyNull(a[:2]) {
			return nil, nil
		}
		r, ok := toRat(a[0])
		if !ok {
			return nil, nil
		}
		s := r.FloatString(int(max(mustInt(a[1]), 0)))
		neg := strings.HasPrefix(s, "-")
		s = strings.TrimPrefix(s, "-")
		ip, fp, _ := strings.Cut(s, ".")
		var b strings.Builder
		for i, c := range ip {
			if i > 0 && (len(ip)-i)%3 == 0 {
				b.WriteByte(',')
			}
			b.WriteRune(c)
		}
		out := b.String()
		if fp != "" {
			out += "." + fp
		}
		if neg {
			out = "-" + out
		}
		return out, nil

	// ---- numbers
	case "ABS":
		if err := need(f, a, 1, 1); err != nil || a[0] == nil {
			return nil, err
		}
		v := a[0]
		if c := compareValues(v, int64(0)); c < 0 {
			return negate(v), nil
		}
		if s, ok := v.(string); ok {
			x, _ := parseNumPrefix(s)
			return math.Abs(x), nil
		}
		return v, nil
	case "ROUND", "TRUNCATE":
		if len(a) == 0 || a[0] == nil {
			return nil, nil
		}
		d := 0
		if len(a) > 1 {
			d = int(mustInt(a[1]))
		}
		if f.Name == "TRUNCATE" && len(a) != 2 {
			return nil, argErr(f)
		}
		return roundValue(a[0], d, f.Name == "TRUNCATE"), nil
	case "FLOOR", "CEIL", "CEILING":
		if a[0] == nil {
			return nil, nil
		}
		if i, ok := a[0].(int64); ok {
			return i, nil
		}
		x, _ := toFloat(a[0])
		if f.Name == "FLOOR" {
			return int64(math.Floor(x)), nil
		}
		return int64(math.Ceil(x)), nil
	case "MOD":
		if err := need(f, a, 2, 2); err != nil || anyNull(a) {
			return nil, err
		}
		return arith("%", a[0], a[1]), nil
	case "POW", "POWER":
		if anyNull(a) || len(a) != 2 {
			return nil, nil
		}
		x, _ := toFloat(a[0])
		y, _ := toFloat(a[1])
		return math.Pow(x, y), nil
	case "SQRT":
		if a[0] == nil {
			return nil, nil
		}
		x, _ := toFloat(a[0])
		if x < 0 {
			return nil, nil
		}
		return math.Sqrt(x), nil
	case "EXP", "LN", "LOG", "LOG2", "LOG10", "SIN", "COS", "TAN", "ASIN", "ACOS", "ATAN", "RADIANS", "DEGREES":
		if anyNull(a) || len(a) == 0 {
			return nil, nil
		}
		x, _ := toFloat(a[len(a)-1])
		switch f.Name {
		case "EXP":
			return math.Exp(x), nil
		case "LN":
			return math.Log(x), nil
		case "LOG":
			if len(a) == 2 {
				b, _ := toFloat(a[0])
				return math.Log(x) / math.Log(b), nil
			}
			return math.Log(x), nil
		case "LOG2":
			return math.Log2(x), nil
		case "LOG10":
			return math.Log10(x), nil
		case "SIN":
			return math.Sin(x), nil
		case "COS":
			return math.Cos(x), nil
		case "TAN":
			return math.Tan(x), nil
		case "ASIN":
			return math.Asin(x), nil
		case "ACOS":
			return math.Acos(x), nil
		case "ATAN":
			return math.Atan(x), nil
		case "RADIANS":
			return x * math.Pi / 180, nil
		case "DEGREES":
			return x * 180 / math.Pi, nil
		}
	case "PI":
		return math.Pi, nil
	case "SIGN":
		if a[0] == nil {
			return nil, nil
		}
		return int64(compareValues(a[0], int64(0))), nil
	case "RAND":
		return mrand.Float64(), nil
	case "CONV":
		if anyNull(a) || len(a) != 3 {
			return nil, nil
		}
		n, err := strconv.ParseInt(toText(a[0]), int(mustInt(a[1])), 64)
		if err != nil {
			return nil, nil
		}
		return strings.ToUpper(strconv.FormatInt(n, int(mustInt(a[2])))), nil

	// ---- dates
	case "NOW", "CURRENT_TIMESTAMP", "LOCALTIME", "LOCALTIMESTAMP", "SYSDATE":
		return now.Format(dateTimeFmt), nil
	case "UTC_TIMESTAMP":
		return now.UTC().Format(dateTimeFmt), nil
	case "CURDATE", "CURRENT_DATE":
		return now.Format("2006-01-02"), nil
	case "UTC_DATE":
		return now.UTC().Format("2006-01-02"), nil
	case "CURTIME", "CURRENT_TIME":
		return now.Format("15:04:05"), nil
	case "UNIX_TIMESTAMP":
		if len(a) == 0 {
			return now.Unix(), nil
		}
		if a[0] == nil {
			return nil, nil
		}
		t, ok := parseTime(a[0])
		if !ok {
			return int64(0), nil
		}
		return t.Unix(), nil
	case "FROM_UNIXTIME":
		if len(a) == 0 || a[0] == nil {
			return nil, nil
		}
		x, _ := toFloat(a[0])
		t := time.Unix(int64(x), 0)
		if len(a) == 2 {
			return dateFormat(t, toText(a[1])), nil
		}
		return t.Format(dateTimeFmt), nil
	case "DATE":
		if a[0] == nil {
			return nil, nil
		}
		t, ok := parseTime(a[0])
		if !ok {
			return nil, nil
		}
		return t.Format("2006-01-02"), nil
	case "TIME":
		if a[0] == nil {
			return nil, nil
		}
		t, ok := parseTime(a[0])
		if !ok {
			return nil, nil
		}
		return t.Format("15:04:05"), nil
	case "YEAR", "MONTH", "DAY", "DAYOFMONTH", "HOUR", "MINUTE", "SECOND", "DAYOFWEEK", "DAYOFYEAR", "WEEKDAY", "QUARTER", "WEEK":
		if a[0] == nil {
			return nil, nil
		}
		t, ok := parseTime(a[0])
		if !ok {
			return nil, nil
		}
		return timePart(f.Name, t), nil
	case "EXTRACT":
		if a[1] == nil {
			return nil, nil
		}
		t, ok := parseTime(a[1])
		if !ok {
			return nil, nil
		}
		return timePart(toText(a[0]), t), nil
	case "DATE_ADD", "DATE_SUB":
		if anyNull(a) {
			return nil, nil
		}
		t, ok := parseTime(a[0])
		if !ok {
			return nil, nil
		}
		n, _ := toInt(a[1])
		if f.Name == "DATE_SUB" {
			n = -n
		}
		t = addInterval(t, n, toText(a[2]))
		if s, ok := a[0].(string); ok && len(strings.TrimSpace(s)) == 10 && !strings.Contains("HOUR MINUTE SECOND", toText(a[2])) {
			return t.Format("2006-01-02"), nil
		}
		return t.Format(dateTimeFmt), nil
	case "DATEDIFF":
		if anyNull(a) || len(a) != 2 {
			return nil, nil
		}
		t1, ok1 := parseTime(a[0])
		t2, ok2 := parseTime(a[1])
		if !ok1 || !ok2 {
			return nil, nil
		}
		d1 := time.Date(t1.Year(), t1.Month(), t1.Day(), 0, 0, 0, 0, time.UTC)
		d2 := time.Date(t2.Year(), t2.Month(), t2.Day(), 0, 0, 0, 0, time.UTC)
		return int64(d1.Sub(d2).Hours() / 24), nil
	case "TIMESTAMPDIFF":
		if anyNull(a) || len(a) != 3 {
			return nil, nil
		}
		unit := strings.ToUpper(toText(a[0]))
		if c, ok := f.Args[0].(*Col); ok {
			unit = strings.ToUpper(c.Name)
		}
		t1, ok1 := parseTime(a[1])
		t2, ok2 := parseTime(a[2])
		if !ok1 || !ok2 {
			return nil, nil
		}
		d := t2.Sub(t1)
		switch unit {
		case "SECOND":
			return int64(d.Seconds()), nil
		case "MINUTE":
			return int64(d.Minutes()), nil
		case "HOUR":
			return int64(d.Hours()), nil
		case "DAY":
			return int64(d.Hours() / 24), nil
		case "WEEK":
			return int64(d.Hours() / 24 / 7), nil
		case "MONTH":
			return int64((t2.Year()-t1.Year())*12 + int(t2.Month()) - int(t1.Month())), nil
		case "YEAR":
			return int64(t2.Year() - t1.Year()), nil
		}
		return nil, fmt.Errorf("unsupported TIMESTAMPDIFF unit %s", unit)
	case "DATE_FORMAT":
		if anyNull(a) || len(a) != 2 {
			return nil, nil
		}
		t, ok := parseTime(a[0])
		if !ok {
			return nil, nil
		}
		return dateFormat(t, toText(a[1])), nil
	case "STR_TO_DATE":
		if anyNull(a) {
			return nil, nil
		}
		return normDateTime(toText(a[0])), nil

	// ---- JSON
	case "JSON_EXTRACT":
		if len(a) < 2 || anyNull(a) {
			return nil, nil
		}
		doc, ok := parseJSONValue(a[0])
		if !ok {
			return nil, fmt.Errorf("Invalid JSON text in argument 1 to function json_extract")
		}
		v, found := jsonPath(doc, toText(a[1]))
		if !found {
			return nil, nil
		}
		return jsonText(v), nil
	case "JSON_UNQUOTE":
		if a[0] == nil {
			return nil, nil
		}
		s := toText(a[0])
		var str string
		if json.Unmarshal([]byte(s), &str) == nil {
			return str, nil
		}
		return s, nil
	case "JSON_VALUE":
		if len(a) < 2 || anyNull(a) {
			return nil, nil
		}
		doc, ok := parseJSONValue(a[0])
		if !ok {
			return nil, nil
		}
		v, found := jsonPath(doc, toText(a[1]))
		if !found || v == nil {
			return nil, nil
		}
		if s, ok := v.(string); ok {
			return s, nil
		}
		return fromDocUntyped(v), nil
	case "JSON_VALID":
		if a[0] == nil {
			return nil, nil
		}
		return boolVal(json.Valid([]byte(toText(a[0])))), nil
	case "JSON_OBJECT":
		if len(a)%2 != 0 {
			return nil, argErr(f)
		}
		m := map[string]any{}
		for i := 0; i < len(a); i += 2 {
			m[toText(a[i])] = jsonValue(a[i+1])
		}
		return jsonText(m), nil
	case "JSON_ARRAY":
		arr := make([]any, len(a))
		for i, v := range a {
			arr[i] = jsonValue(v)
		}
		return jsonText(arr), nil
	case "JSON_LENGTH":
		if len(a) == 0 || a[0] == nil {
			return nil, nil
		}
		doc, ok := parseJSONValue(a[0])
		if !ok {
			return nil, nil
		}
		if len(a) > 1 {
			v, found := jsonPath(doc, toText(a[1]))
			if !found {
				return nil, nil
			}
			doc = v
		}
		switch d := doc.(type) {
		case map[string]any:
			return int64(len(d)), nil
		case []any:
			return int64(len(d)), nil
		}
		return int64(1), nil
	case "JSON_TYPE":
		doc, ok := parseJSONValue(a[0])
		if !ok {
			return nil, nil
		}
		switch d := doc.(type) {
		case map[string]any:
			return "OBJECT", nil
		case []any:
			return "ARRAY", nil
		case string:
			return "STRING", nil
		case bool:
			return "BOOLEAN", nil
		case nil:
			return "NULL", nil
		case json.Number:
			if strings.ContainsAny(string(d), ".eE") {
				return "DOUBLE", nil
			}
			return "INTEGER", nil
		}
	case "JSON_KEYS":
		doc, ok := parseJSONValue(a[0])
		if !ok {
			return nil, nil
		}
		m, ok := doc.(map[string]any)
		if !ok {
			return nil, nil
		}
		var keys []any
		for k := range m {
			keys = append(keys, k)
		}
		return jsonText(keys), nil
	case "JSON_CONTAINS":
		if len(a) < 2 || anyNull(a) {
			return nil, nil
		}
		doc, ok1 := parseJSONValue(a[0])
		want, ok2 := parseJSONValue(a[1])
		if !ok1 || !ok2 {
			return nil, nil
		}
		if len(a) > 2 {
			v, found := jsonPath(doc, toText(a[2]))
			if !found {
				return nil, nil
			}
			doc = v
		}
		return boolVal(jsonContains(doc, want)), nil
	case "JSON_SET", "JSON_INSERT", "JSON_REPLACE", "JSON_REMOVE":
		if len(a) == 0 || a[0] == nil {
			return nil, nil
		}
		doc, ok := parseJSONValue(a[0])
		if !ok {
			return nil, fmt.Errorf("Invalid JSON text in argument 1 to function %s", strings.ToLower(f.Name))
		}
		if f.Name == "JSON_REMOVE" {
			for _, p := range a[1:] {
				doc = jsonModify(doc, toText(p), nil, "REMOVE")
			}
			return jsonText(doc), nil
		}
		for i := 1; i+1 < len(a); i += 2 {
			doc = jsonModify(doc, toText(a[i]), jsonValue(a[i+1]), f.Name)
		}
		return jsonText(doc), nil
	case "JSON_QUOTE":
		if a[0] == nil {
			return nil, nil
		}
		return jsonText(toText(a[0])), nil
	}
	return nil, fmt.Errorf("FUNCTION %s does not exist", strings.ToLower(f.Name))
}

func mustInt(v Value) int64 {
	n, _ := toInt(v)
	return n
}

func roundValue(v Value, d int, trunc bool) Value {
	switch x := v.(type) {
	case int64:
		if d >= 0 {
			return x
		}
		p := int64(math.Pow10(-d))
		if trunc {
			return x / p * p
		}
		return int64(math.Round(float64(x)/float64(p))) * p
	case float64:
		p := math.Pow10(d)
		if trunc {
			return math.Trunc(x*p) / p
		}
		return math.Round(x*p) / p
	}
	r, ok := toRat(v)
	if !ok {
		return nil
	}
	if d < 0 {
		f, _ := r.Float64()
		p := math.Pow10(-d)
		if trunc {
			return int64(math.Trunc(f/p) * p)
		}
		return int64(math.Round(f/p) * p)
	}
	if trunc {
		s := r.FloatString(d + 1)
		return Dec(s[:len(s)-1])
	}
	// round half away from zero
	scale := new(big.Rat).SetFloat64(math.Pow10(d))
	x := new(big.Rat).Mul(r, scale)
	half := big.NewRat(1, 2)
	if x.Sign() < 0 {
		x.Sub(x, half)
	} else {
		x.Add(x, half)
	}
	q := new(big.Int).Quo(x.Num(), x.Denom())
	res := new(big.Rat).SetFrac(q, big.NewInt(1))
	res.Quo(res, scale)
	if d == 0 {
		if _, isDec := v.(Dec); !isDec {
			return res.Num().Int64()
		}
	}
	return Dec(res.FloatString(d))
}

func castValue(v Value, typ string, scale int) Value {
	if v == nil {
		return nil
	}
	switch typ {
	case "SIGNED", "INT", "INTEGER":
		n, _ := toInt(v)
		return n
	case "UNSIGNED":
		if u, ok := v.(uint64); ok {
			return u
		}
		n, _ := toInt(v)
		return uint64(n)
	case "DECIMAL":
		return toDec(v, scale)
	case "DOUBLE", "FLOAT", "REAL":
		f, _ := toFloat(v)
		return f
	case "CHAR", "VARCHAR", "NCHAR", "TEXT":
		return toText(v)
	case "BINARY":
		return []byte(toText(v))
	case "DATE":
		t, ok := parseTime(v)
		if !ok {
			return nil
		}
		return t.Format("2006-01-02")
	case "DATETIME", "TIMESTAMP":
		t, ok := parseTime(v)
		if !ok {
			return nil
		}
		return t.Format(dateTimeFmt)
	case "JSON":
		s := toText(v)
		if json.Valid([]byte(s)) {
			return s
		}
		return jsonText(s)
	}
	return v
}

func parseTime(v Value) (time.Time, bool) {
	switch x := v.(type) {
	case int64:
		// 20240102 or 20240102030405
		s := strconv.FormatInt(x, 10)
		if len(s) == 8 {
			t, err := time.ParseInLocation("20060102", s, time.Local)
			return t, err == nil
		}
		if len(s) == 14 {
			t, err := time.ParseInLocation("20060102150405", s, time.Local)
			return t, err == nil
		}
		return time.Time{}, false
	}
	s := strings.TrimSpace(toText(v))
	for _, layout := range []string{dateTimeFmt, "2006-01-02 15:04:05.999999", "2006-01-02", "2006-01-02T15:04:05", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, true
		}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.Local(), true
	}
	return time.Time{}, false
}

func timePart(unit string, t time.Time) Value {
	switch strings.ToUpper(unit) {
	case "YEAR":
		return int64(t.Year())
	case "MONTH":
		return int64(t.Month())
	case "DAY", "DAYOFMONTH":
		return int64(t.Day())
	case "HOUR":
		return int64(t.Hour())
	case "MINUTE":
		return int64(t.Minute())
	case "SECOND":
		return int64(t.Second())
	case "DAYOFWEEK":
		return int64(t.Weekday()) + 1
	case "WEEKDAY":
		return int64((int(t.Weekday()) + 6) % 7)
	case "DAYOFYEAR":
		return int64(t.YearDay())
	case "QUARTER":
		return int64((int(t.Month())-1)/3 + 1)
	case "WEEK":
		_, w := t.ISOWeek()
		return int64(w)
	}
	return nil
}

func addInterval(t time.Time, n int64, unit string) time.Time {
	switch strings.ToUpper(unit) {
	case "MICROSECOND":
		return t.Add(time.Duration(n) * time.Microsecond)
	case "SECOND":
		return t.Add(time.Duration(n) * time.Second)
	case "MINUTE":
		return t.Add(time.Duration(n) * time.Minute)
	case "HOUR":
		return t.Add(time.Duration(n) * time.Hour)
	case "DAY":
		return t.AddDate(0, 0, int(n))
	case "WEEK":
		return t.AddDate(0, 0, int(n)*7)
	case "MONTH":
		return t.AddDate(0, int(n), 0)
	case "QUARTER":
		return t.AddDate(0, int(n)*3, 0)
	case "YEAR":
		return t.AddDate(int(n), 0, 0)
	}
	return t
}

func dateFormat(t time.Time, f string) string {
	var b strings.Builder
	for i := 0; i < len(f); i++ {
		if f[i] != '%' || i+1 == len(f) {
			b.WriteByte(f[i])
			continue
		}
		i++
		switch f[i] {
		case 'Y':
			b.WriteString(t.Format("2006"))
		case 'y':
			b.WriteString(t.Format("06"))
		case 'm':
			b.WriteString(t.Format("01"))
		case 'c':
			b.WriteString(strconv.Itoa(int(t.Month())))
		case 'd':
			b.WriteString(t.Format("02"))
		case 'e':
			b.WriteString(strconv.Itoa(t.Day()))
		case 'H':
			b.WriteString(t.Format("15"))
		case 'k':
			b.WriteString(strconv.Itoa(t.Hour()))
		case 'h', 'I':
			b.WriteString(t.Format("03"))
		case 'l':
			b.WriteString(t.Format("3"))
		case 'i':
			b.WriteString(t.Format("04"))
		case 's', 'S':
			b.WriteString(t.Format("05"))
		case 'p':
			b.WriteString(t.Format("PM"))
		case 'M':
			b.WriteString(t.Format("January"))
		case 'b':
			b.WriteString(t.Format("Jan"))
		case 'W':
			b.WriteString(t.Format("Monday"))
		case 'a':
			b.WriteString(t.Format("Mon"))
		case 'j':
			fmt.Fprintf(&b, "%03d", t.YearDay())
		case 'T':
			b.WriteString(t.Format("15:04:05"))
		case 'r':
			b.WriteString(t.Format("03:04:05 PM"))
		case 'f':
			fmt.Fprintf(&b, "%06d", t.Nanosecond()/1000)
		case 'w':
			b.WriteString(strconv.Itoa(int(t.Weekday())))
		case '%':
			b.WriteByte('%')
		default:
			b.WriteByte(f[i])
		}
	}
	return b.String()
}

// ---- JSON helpers -------------------------------------------------------------------

func parseJSONValue(v Value) (any, bool) {
	s := toText(v)
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, false
	}
	return out, true
}

// jsonValue turns a SQL value into a JSON value; text that is JSON stays JSON.
func jsonValue(v Value) any {
	switch x := v.(type) {
	case nil:
		return nil
	case int64, uint64, float64:
		return x
	case Dec:
		return json.Number(string(x))
	case string:
		if obj, ok := maybeJSON(x); ok {
			return obj
		}
		return x
	case []byte:
		return string(x)
	}
	return v
}

var pathPart = regexp.MustCompile(`\.("[^"]*"|[^.\[]+)|\[(\d+|\*)\]`)

// jsonPath reads $.a.b[0] from doc.
func jsonPath(doc any, path string) (any, bool) {
	path = strings.TrimSpace(path)
	if !strings.HasPrefix(path, "$") {
		return nil, false
	}
	cur := doc
	for _, m := range pathPart.FindAllStringSubmatch(path[1:], -1) {
		if m[1] != "" {
			key := strings.Trim(m[1], `"`)
			obj, ok := cur.(map[string]any)
			if !ok {
				return nil, false
			}
			if cur, ok = obj[key]; !ok {
				return nil, false
			}
			continue
		}
		arr, ok := cur.([]any)
		if !ok {
			return nil, false
		}
		i, _ := strconv.Atoi(m[2])
		if i >= len(arr) {
			return nil, false
		}
		cur = arr[i]
	}
	return cur, true
}

func jsonModify(doc any, path string, val any, mode string) any {
	parts := pathPart.FindAllStringSubmatch(strings.TrimPrefix(strings.TrimSpace(path), "$"), -1)
	if len(parts) == 0 {
		if mode == "JSON_SET" || mode == "JSON_REPLACE" {
			return val
		}
		return doc
	}
	var set func(cur any, i int) any
	set = func(cur any, i int) any {
		m := parts[i]
		last := i == len(parts)-1
		if m[1] != "" {
			key := strings.Trim(m[1], `"`)
			obj, ok := cur.(map[string]any)
			if !ok {
				return cur
			}
			old, exists := obj[key]
			if last {
				switch mode {
				case "REMOVE":
					delete(obj, key)
				case "JSON_SET":
					obj[key] = val
				case "JSON_INSERT":
					if !exists {
						obj[key] = val
					}
				case "JSON_REPLACE":
					if exists {
						obj[key] = val
					}
				}
				return obj
			}
			if !exists {
				if mode != "JSON_SET" && mode != "JSON_INSERT" {
					return obj
				}
				old = map[string]any{}
			}
			obj[key] = set(old, i+1)
			return obj
		}
		arr, ok := cur.([]any)
		if !ok {
			return cur
		}
		idx, _ := strconv.Atoi(m[2])
		if last {
			switch {
			case mode == "REMOVE" && idx < len(arr):
				return append(arr[:idx], arr[idx+1:]...)
			case idx < len(arr) && (mode == "JSON_SET" || mode == "JSON_REPLACE"):
				arr[idx] = val
			case idx >= len(arr) && (mode == "JSON_SET" || mode == "JSON_INSERT"):
				arr = append(arr, val)
			}
			return arr
		}
		if idx < len(arr) {
			arr[idx] = set(arr[idx], i+1)
		}
		return arr
	}
	return set(doc, 0)
}

func jsonContains(doc, want any) bool {
	switch w := want.(type) {
	case map[string]any:
		d, ok := doc.(map[string]any)
		if !ok {
			return false
		}
		for k, v := range w {
			if dv, ok := d[k]; !ok || !jsonContains(dv, v) {
				return false
			}
		}
		return true
	case []any:
		for _, v := range w {
			if !jsonContains(doc, v) {
				return false
			}
		}
		return true
	}
	if arr, ok := doc.([]any); ok {
		for _, v := range arr {
			if jsonContains(v, want) {
				return true
			}
		}
		return false
	}
	return fmt.Sprint(doc) == fmt.Sprint(want)
}
