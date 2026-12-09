package sql

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/ItsJeDevLucas/duodb/db"
)

// IndexDef is a non-unique KEY of a table. Unique keys live in Table.Uniques.
type IndexDef struct {
	Name string   `json:"name"`
	Cols []string `json:"cols"`
}

// sqlSource marks the db indexes that belong to table keys
const sqlSource = "sql"

func (t *Table) keyNameTaken(name string) bool {
	if strings.EqualFold(name, "PRIMARY") {
		return true
	}
	for _, ix := range t.Indexes {
		if strings.EqualFold(ix.Name, name) {
			return true
		}
	}
	for _, u := range t.Uniques {
		if strings.EqualFold(u[0], name) {
			return true
		}
	}
	return false
}

// addIndex adds a KEY; without a name it is named after its first column, like
// MySQL
func (t *Table) addIndex(name string, cols []string) string {
	if name == "" {
		name = cols[0]
		for i := 2; t.keyNameTaken(name); i++ {
			name = cols[0] + "_" + strconv.Itoa(i)
		}
	}
	t.Indexes = append(t.Indexes, IndexDef{Name: name, Cols: cols})
	return name
}

// dbIndexes is what the table's keys need in the db layer
func (t *Table) dbIndexes() []db.Index {
	var out []db.Index
	field := func(name string) string {
		if _, c := t.col(name); c != nil {
			return c.Name
		}
		return name
	}
	fields := func(cols []string) []string {
		f := make([]string, len(cols))
		for i, c := range cols {
			f[i] = field(c)
		}
		return f
	}
	for _, u := range t.Uniques {
		out = append(out, db.Index{Name: "unique:" + strings.ToLower(strings.Join(u, ",")), Fields: fields(u), Source: sqlSource})
	}
	for _, ix := range t.Indexes {
		out = append(out, db.Index{Name: "key:" + strings.ToLower(ix.Name), Fields: fields(ix.Cols), Source: sqlSource})
	}
	return out
}

// syncIndexes makes the db indexes match the table's keys. Unique keys are not
// unique in the db layer: SQL checks them itself, with MySQL's rules
func syncIndexes(tx *db.Tx, t *Table) error {
	if t.inferred || t.virtual {
		return nil
	}
	want := t.dbIndexes()
	same := func(a, b db.Index) bool {
		return strings.EqualFold(a.Name, b.Name) && strings.Join(a.Fields, "\x00") == strings.Join(b.Fields, "\x00") && a.Unique == b.Unique
	}
	have := tx.Indexes(t.Name)
	for _, h := range have {
		if h.Source != sqlSource {
			continue
		}
		keep := false
		for _, w := range want {
			if same(h, w) {
				keep = true
				break
			}
		}
		if !keep {
			if err := tx.DropIndex(t.Name, h.Name); err != nil {
				return err
			}
		}
	}
	have = tx.Indexes(t.Name)
	for _, w := range want {
		found := false
		for _, h := range have {
			if same(h, w) {
				found = true
				break
			}
		}
		if !found {
			if err := tx.CreateIndex(t.Name, w); err != nil {
				return err
			}
		}
	}
	return nil
}

// SyncAllIndexes builds the indexes of every table that does not have them
// yet, such as tables made before DuoDB had indexes. The server runs it at start.
func SyncAllIndexes(d *db.DB) (int, error) {
	n := 0
	err := d.Update(func(tx *db.Tx) error {
		for _, coll := range tx.CollectionsTx() {
			t, err := loadTable(tx, coll)
			if err != nil || t == nil {
				continue
			}
			before := len(tx.Indexes(coll))
			if err := syncIndexes(tx, t); err != nil {
				return fmt.Errorf("indexes of %s: %w", coll, err)
			}
			if len(tx.Indexes(coll)) != before {
				n++
			}
		}
		return nil
	})
	return n, err
}

// statements

func (r *run) createIndex(n *CreateIndex) (*Result, error) {
	t, err := r.table(n.Table)
	if err != nil {
		return nil, err
	}
	if t.virtual {
		return nil, sqlErr(1044, "42000", "Access denied to system table")
	}
	if t.inferred {
		return nil, sqlErr(1105, "HY000", "Table '%s' has no definition; run CREATE TABLE IF NOT EXISTS with its columns first, or add an index through the document API", t.Name)
	}
	t = cloneTable(t)
	if t.keyNameTaken(n.Name) {
		if n.IfNotExists {
			return &Result{Warnings: 1}, nil
		}
		return nil, sqlErr(1061, "42000", "Duplicate key name '%s'", n.Name)
	}
	if err := r.addKey(t, n.Name, n.Cols, n.Unique); err != nil {
		return nil, err
	}
	if err := saveTable(r.tx, t); err != nil {
		return nil, err
	}
	r.forget(t.Name)
	return ok(), nil
}

func (r *run) addKey(t *Table, name string, cols []string, unique bool) error {
	for _, c := range cols {
		if j, _ := t.col(c); j < 0 {
			return sqlErr(1072, "42000", "Key column '%s' doesn't exist in table", c)
		}
	}
	if !unique {
		t.addIndex(name, cols)
		return nil
	}
	t.Uniques = append(t.Uniques, cols)
	seen := map[string]bool{}
	var dup error
	err := r.tx.ScanDocs(t.Name, func(id string, doc map[string]any) bool {
		row := rowFromDoc(t, "", id, doc)
		if k, ok := uniqueKey(t, cols, row.vals); ok {
			if seen[k] {
				dup = errDup(dupValue(t, cols, row.vals), cols[0])
				return false
			}
			seen[k] = true
		}
		return true
	})
	if err != nil {
		return err
	}
	return dup
}

// dropKeyByName removes a KEY or UNIQUE key; it reports whether one was found
func (t *Table) dropKeyByName(name string) bool {
	for i, ix := range t.Indexes {
		if strings.EqualFold(ix.Name, name) {
			t.Indexes = append(t.Indexes[:i:i], t.Indexes[i+1:]...)
			return true
		}
	}
	for i, u := range t.Uniques {
		if strings.EqualFold(u[0], name) {
			t.Uniques = append(t.Uniques[:i:i], t.Uniques[i+1:]...)
			return true
		}
	}
	return false
}

func (r *run) dropIndex(n *DropIndex) (*Result, error) {
	t, err := r.table(n.Table)
	if err != nil {
		return nil, err
	}
	if t.virtual || t.inferred {
		return &Result{Warnings: 1}, nil
	}
	t = cloneTable(t)
	if strings.EqualFold(n.Name, "PRIMARY") {
		return nil, sqlErr(1091, "42000", "Use ALTER TABLE ... DROP PRIMARY KEY")
	}
	if !t.dropKeyByName(n.Name) {
		// keys from before DuoDB stored them are not known: nothing to drop
		return &Result{Warnings: 1}, nil
	}
	if err := saveTable(r.tx, t); err != nil {
		return nil, err
	}
	r.forget(t.Name)
	return ok(), nil
}

func cloneTable(t *Table) *Table {
	c := *t
	c.Columns = append([]Column(nil), t.Columns...)
	c.PK = append([]string(nil), t.PK...)
	c.Uniques = nil
	for _, u := range t.Uniques {
		c.Uniques = append(c.Uniques, append([]string(nil), u...))
	}
	c.Indexes = nil
	for _, ix := range t.Indexes {
		c.Indexes = append(c.Indexes, IndexDef{Name: ix.Name, Cols: append([]string(nil), ix.Cols...)})
	}
	return &c
}

// lookups

// indexValue turns a constant into the form the column's index stores, or false
// when the index can not answer a comparison with it the way MySQL would
func indexValue(v Value, c *Column, forRange bool) (any, bool) {
	switch {
	case c.isInt() || c.Type == "DECIMAL" || c.Type == "NUMERIC" || c.Type == "FLOAT" || c.Type == "DOUBLE" || c.Type == "REAL":
		switch x := v.(type) {
		case int64, uint64, float64, Dec:
			return toDoc(x, nil), true
		case string:
			s := strings.TrimSpace(x)
			if _, err := strconv.ParseFloat(s, 64); err != nil || s == "" {
				return nil, false
			}
			return json.Number(s), true
		}
	case c.isText() && c.Type != "JSON":
		s, isStr := v.(string)
		if !isStr {
			return nil, false
		}
		if _, isJSON := maybeJSON(s); isJSON {
			if forRange {
				return nil, false
			}
			return toDoc(s, c), true
		}
		return s, true
	case c.Type == "DATE" || c.Type == "DATETIME" || c.Type == "TIMESTAMP":
		switch v.(type) {
		case string, int64:
		default:
			return nil, false
		}
		cv, err := coerceWrite(v, c)
		if err != nil {
			return nil, false
		}
		if s, isStr := cv.(string); isStr {
			return s, true
		}
	}
	return nil, false
}

type indexCond struct {
	eq     map[string]Value  // column (lower case) = constant
	in     map[string][]Expr // column IN (constants)
	lo, hi map[string]*bound
}

type bound struct {
	v    Value
	incl bool
}

func splitAnd(x Expr) []Expr {
	if b, isBin := x.(*Binary); isBin && b.Op == "AND" {
		return append(splitAnd(b.L), splitAnd(b.R)...)
	}
	if x == nil {
		return nil
	}
	return []Expr{x}
}

var flipOp = map[string]string{"=": "=", "<": ">", "<=": ">=", ">": "<", ">=": "<="}

// constValue evaluates an expression that does not depend on any row
func constValue(x Expr, ev *evaluator) (Value, bool) {
	switch x.(type) {
	case *SubQuery, *Exists, *Col:
		return nil, false
	}
	v, err := ev.eval(x, &scope{})
	return v, err == nil
}

// conditions collects what WHERE says about single columns of alias
func conditions(t *Table, alias string, where Expr, ev *evaluator) indexCond {
	ic := indexCond{eq: map[string]Value{}, in: map[string][]Expr{}, lo: map[string]*bound{}, hi: map[string]*bound{}}
	mine := func(x Expr) string {
		c, isCol := x.(*Col)
		if !isCol || (c.Table != "" && !strings.EqualFold(c.Table, alias)) {
			return ""
		}
		if _, col := t.col(c.Name); col == nil {
			return ""
		}
		return strings.ToLower(c.Name)
	}
	setLo := func(col string, v Value, incl bool) {
		if cur := ic.lo[col]; cur == nil || compareValues(v, cur.v) > 0 {
			ic.lo[col] = &bound{v, incl}
		}
	}
	setHi := func(col string, v Value, incl bool) {
		if cur := ic.hi[col]; cur == nil || compareValues(v, cur.v) < 0 {
			ic.hi[col] = &bound{v, incl}
		}
	}
	for _, x := range splitAnd(where) {
		switch n := x.(type) {
		case *Binary:
			op, ok := flipOp[n.Op]
			if !ok {
				continue
			}
			col, other := mine(n.L), n.R
			if col == "" {
				col, other = mine(n.R), n.L
				n2 := *n
				n2.Op = op
				n = &n2
			}
			if col == "" {
				continue
			}
			v, isConst := constValue(other, ev)
			if !isConst {
				continue
			}
			switch n.Op {
			case "=":
				ic.eq[col] = v
			case ">":
				setLo(col, v, false)
			case ">=":
				setLo(col, v, true)
			case "<":
				setHi(col, v, false)
			case "<=":
				setHi(col, v, true)
			}
		case *Between:
			col := mine(n.X)
			if col == "" || n.Not {
				continue
			}
			lo, ok1 := constValue(n.Lo, ev)
			hi, ok2 := constValue(n.Hi, ev)
			if ok1 && ok2 {
				setLo(col, lo, true)
				setHi(col, hi, true)
			}
		case *InExpr:
			col := mine(n.X)
			if col == "" || n.Not || n.Sub != nil || len(n.List) == 0 {
				continue
			}
			ic.in[col] = n.List
		}
	}
	return ic
}

// idxLookup finds the rows WHERE can narrow down to through an index. The ids it
// returns are candidates: WHERE still runs on every row
func (r *run) idxLookup(t *Table, alias string, where Expr, ev *evaluator) ([]string, bool) {
	if where == nil || t.inferred || t.virtual {
		return nil, false
	}
	list := r.tx.Indexes(t.Name)
	if len(list) == 0 {
		return nil, false
	}
	ic := conditions(t, alias, where, ev)
	if len(ic.eq) == 0 && len(ic.in) == 0 && len(ic.lo) == 0 && len(ic.hi) == 0 {
		return nil, false
	}
	type plan struct {
		ix     db.Index
		eq     []any
		in     [][]any // values for the field after eq, one scan each
		lo, hi *db.Bound
		score  int
		none   bool // a NULL makes the condition match nothing
	}
	var best *plan
	for _, ix := range list {
		p := &plan{ix: ix}
		usable := true
		for _, f := range ix.Fields {
			_, c := t.col(f)
			if c == nil || c.Name != f {
				usable = false
				break
			}
		}
		if !usable {
			continue
		}
		for _, f := range ix.Fields {
			_, c := t.col(f)
			key := strings.ToLower(f)
			if v, has := ic.eq[key]; has {
				if v == nil {
					p.none = true
					break
				}
				iv, ok := indexValue(v, c, false)
				if !ok {
					break
				}
				p.eq = append(p.eq, iv)
				continue
			}
			if inList, has := ic.in[key]; has && len(inList) <= 1000 {
				var vals [][]any
				ok := true
				for _, e := range inList {
					v, isConst := constValue(e, ev)
					if !isConst {
						ok = false
						break
					}
					if v == nil {
						continue
					}
					iv, good := indexValue(v, c, false)
					if !good {
						ok = false
						break
					}
					vals = append(vals, append(append([]any(nil), p.eq...), iv))
				}
				if ok {
					p.in = vals
					if len(vals) == 0 {
						p.none = true
					}
				}
				break
			}
			lo, hi := ic.lo[key], ic.hi[key]
			if lo != nil || hi != nil {
				if (lo != nil && lo.v == nil) || (hi != nil && hi.v == nil) {
					p.none = true
					break
				}
				ok := true
				if lo != nil {
					iv, good := indexValue(lo.v, c, true)
					ok = good
					p.lo = &db.Bound{Value: iv, Inclusive: lo.incl}
				}
				if hi != nil && ok {
					iv, good := indexValue(hi.v, c, true)
					ok = good
					p.hi = &db.Bound{Value: iv, Inclusive: hi.incl}
				}
				if ok && p.lo != nil && p.hi != nil && db.AppendIndexValue(nil, p.lo.Value)[0] != db.AppendIndexValue(nil, p.hi.Value)[0] {
					ok = false
				}
				if !ok {
					p.lo, p.hi = nil, nil
				}
			}
			break
		}
		if p.none {
			return nil, true
		}
		switch {
		case len(p.eq) == len(ix.Fields):
			p.score = 100 + len(p.eq)
		case p.in != nil:
			p.score = 50 + len(p.eq)*4
		case len(p.eq) > 0:
			p.score = len(p.eq)*4 + 2
			if p.lo != nil || p.hi != nil {
				p.score++
			}
		case p.lo != nil || p.hi != nil:
			p.score = 1
		default:
			continue
		}
		if best == nil || p.score > best.score {
			best = p
		}
	}
	if best == nil {
		return nil, false
	}
	if best.in != nil {
		var ids []string
		seen := map[string]bool{}
		for _, eq := range best.in {
			got, err := r.tx.IndexScan(t.Name, best.ix.Name, eq, nil, nil)
			if err != nil {
				return nil, false
			}
			for _, id := range got {
				if !seen[id] {
					seen[id] = true
					ids = append(ids, id)
				}
			}
		}
		return ids, true
	}
	ids, err := r.tx.IndexScan(t.Name, best.ix.Name, best.eq, best.lo, best.hi)
	if err != nil {
		return nil, false
	}
	// text kept as JSON objects sits apart from other text in the index; a range
	// on a text column has to look at those rows too
	if best.lo != nil || best.hi != nil {
		if _, c := t.col(best.ix.Fields[len(best.eq)]); c != nil && c.isText() {
			more, err := r.tx.IndexScan(t.Name, best.ix.Name, best.eq, &db.Bound{Value: db.AnyJSON, Inclusive: true}, nil)
			if err != nil {
				return nil, false
			}
			ids = append(ids, more...)
		}
	}
	return ids, true
}

// unique keys through an index

// uniqueCandidates returns the ids of rows that may share the unique key cols
// with vals, or false when there is no index for the key
func (r *run) uniqueCandidates(t *Table, cols []string, vals []Value) ([]string, bool) {
	if t.inferred {
		return nil, false
	}
	fields := make([]string, len(cols))
	eq := make([]any, len(cols))
	for i, name := range cols {
		j, c := t.col(name)
		if c == nil {
			return nil, false
		}
		fields[i] = c.Name
		eq[i] = toDoc(vals[j], c)
	}
	ix, found := db.FindIndex(r.tx.Indexes(t.Name), fields...)
	if !found {
		return nil, false
	}
	ids, err := r.tx.IndexScan(t.Name, ix.Name, eq, nil, nil)
	if err != nil {
		return nil, false
	}
	return ids, true
}

// joins

// refersTo reports whether x uses a column of alias (or any column when the
// table can not be told)
func refersTo(x Expr, alias string, t *Table) bool {
	found := false
	var walk func(Expr)
	walk = func(x Expr) {
		if found || x == nil {
			return
		}
		switch n := x.(type) {
		case *Col:
			if strings.EqualFold(n.Table, alias) {
				found = true
			} else if n.Table == "" {
				if _, c := t.col(n.Name); c != nil {
					found = true
				}
			}
		case *Unary:
			walk(n.X)
		case *Binary:
			walk(n.L)
			walk(n.R)
		case *Func:
			for _, a := range n.Args {
				walk(a)
			}
		case *InExpr:
			walk(n.X)
			for _, a := range n.List {
				walk(a)
			}
			if n.Sub != nil {
				found = true
			}
		case *Between:
			walk(n.X)
			walk(n.Lo)
			walk(n.Hi)
		case *IsNull:
			walk(n.X)
		case *Like:
			walk(n.X)
			walk(n.Pat)
		case *Case:
			walk(n.Operand)
			for _, w := range n.Whens {
				walk(w.Cond)
				walk(w.Then)
			}
			walk(n.Else)
		case *SubQuery, *Exists, *ValuesRef, *Default:
			found = true
		}
	}
	walk(x)
	return found
}

// joinProbe looks up rows of a joined table through an index on the column that
// ON compares with the tables before it
type joinProbe struct {
	ix    db.Index
	col   *Column
	other Expr
	cache map[string][]*boundRow
}

func (r *run) joinIndex(t *Table, alias string, on Expr) *joinProbe {
	if on == nil || t.inferred || t.virtual {
		return nil
	}
	list := r.tx.Indexes(t.Name)
	if len(list) == 0 {
		return nil
	}
	for _, x := range splitAnd(on) {
		b, isBin := x.(*Binary)
		if !isBin || b.Op != "=" {
			continue
		}
		for _, pair := range [][2]Expr{{b.L, b.R}, {b.R, b.L}} {
			c, isCol := pair[0].(*Col)
			if !isCol || !strings.EqualFold(c.Table, alias) {
				continue
			}
			_, col := t.col(c.Name)
			if col == nil || refersTo(pair[1], alias, t) {
				continue
			}
			if ix, found := db.FindIndex(list, col.Name); found {
				return &joinProbe{ix: ix, col: col, other: pair[1], cache: map[string][]*boundRow{}}
			}
		}
	}
	return nil
}

// rows returns the joined table's rows that can match sc, or false when the
// index can not tell (then all rows are used)
func (p *joinProbe) rows(r *run, t *Table, alias string, sc *scope, ev *evaluator) ([]*boundRow, bool) {
	v, err := ev.eval(p.other, sc)
	if err != nil {
		return nil, false
	}
	if v == nil {
		return nil, true
	}
	iv, ok := indexValue(v, p.col, false)
	if !ok {
		return nil, false
	}
	key := string(db.AppendIndexValue(nil, iv))
	if rows, hit := p.cache[key]; hit {
		return rows, true
	}
	ids, err := r.tx.IndexScan(t.Name, p.ix.Name, []any{iv}, nil, nil)
	if err != nil {
		return nil, false
	}
	var rows []*boundRow
	for _, id := range ids {
		doc, err := r.tx.GetDoc(t.Name, id)
		if err != nil {
			continue
		}
		rows = append(rows, rowFromDoc(t, alias, id, doc))
	}
	p.cache[key] = rows
	return rows, true
}

// qualifiedOnly reports whether every column in x is written as alias.col and x
// has no subquery
func qualifiedOnly(x Expr, alias string) bool {
	okay, cols := true, 0
	var walk func(Expr)
	walk = func(x Expr) {
		if !okay || x == nil {
			return
		}
		switch n := x.(type) {
		case *Col:
			cols++
			if !strings.EqualFold(n.Table, alias) {
				okay = false
			}
		case *Unary:
			walk(n.X)
		case *Binary:
			walk(n.L)
			walk(n.R)
		case *Func:
			for _, a := range n.Args {
				walk(a)
			}
		case *InExpr:
			walk(n.X)
			for _, a := range n.List {
				walk(a)
			}
			if n.Sub != nil {
				okay = false
			}
		case *Between:
			walk(n.X)
			walk(n.Lo)
			walk(n.Hi)
		case *IsNull:
			walk(n.X)
		case *Like:
			walk(n.X)
			walk(n.Pat)
		case *Case:
			walk(n.Operand)
			for _, w := range n.Whens {
				walk(w.Cond)
				walk(w.Then)
			}
			walk(n.Else)
		case *Lit, *Param, *Var:
		default:
			okay = false
		}
	}
	walk(x)
	return okay && cols > 0
}
