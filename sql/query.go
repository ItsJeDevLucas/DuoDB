package sql

import (
	"sort"
	"strconv"
	"strings"
)

// subquery runs a subquery. A subquery that does not use the outer row runs once
// per statement; a correlated one runs for every outer row
func (r *run) subquery(sel *Select, sc *scope) (*Result, error) {
	if res, ok := r.subs[sel]; ok {
		return res, nil
	}
	if !r.corr[sel] {
		res, err := r.selectStmt(sel, nil)
		if err == nil {
			if r.subs == nil {
				r.subs = map[*Select]*Result{}
			}
			r.subs[sel] = res
			return res, nil
		}
		if !strings.HasPrefix(err.Error(), "Unknown column") || sc == nil {
			return nil, err
		}
		if r.corr == nil {
			r.corr = map[*Select]bool{}
		}
		r.corr[sel] = true
	}
	return r.selectStmt(sel, sc)
}

func (r *run) selectStmt(sel *Select, outer *scope) (*Result, error) {
	if sel.Union != nil {
		return r.union(sel, outer)
	}
	return r.selectCore(sel, outer)
}

func (r *run) union(sel *Select, outer *scope) (*Result, error) {
	var parts []*Select
	for s := sel; s != nil; s = s.Union {
		parts = append(parts, s)
	}
	last := *parts[len(parts)-1]
	order, limit, offset := last.OrderBy, last.Limit, last.Offset
	last.OrderBy, last.Limit, last.Offset = nil, nil, nil
	parts[len(parts)-1] = &last
	var res *Result
	for i, p := range parts {
		one := *p
		one.Union = nil
		pr, err := r.selectCore(&one, outer)
		if err != nil {
			return nil, err
		}
		if res == nil {
			res = pr
			continue
		}
		if len(pr.Columns) != len(res.Columns) {
			return nil, sqlErr(1222, "21000", "The used SELECT statements have a different number of columns")
		}
		res.Rows = append(res.Rows, pr.Rows...)
		if !parts[i-1].UnionAll {
			res.Rows = distinctRows(res.Rows)
		}
	}
	if len(order) > 0 {
		idx := make([]int, len(order))
		for i, o := range order {
			idx[i] = -1
			switch x := o.Expr.(type) {
			case *Lit:
				if n, ok := toInt(x.V); ok && n >= 1 && int(n) <= len(res.Columns) {
					idx[i] = int(n) - 1
				}
			case *Col:
				for j, c := range res.Columns {
					if strings.EqualFold(c.Name, x.Name) {
						idx[i] = j
						break
					}
				}
			}
			if idx[i] < 0 {
				return nil, sqlErr(1054, "42S22", "Unknown column in 'order clause' of UNION")
			}
		}
		sort.SliceStable(res.Rows, func(a, b int) bool {
			for i, o := range order {
				c := compareNull(res.Rows[a][idx[i]], res.Rows[b][idx[i]])
				if c != 0 {
					if o.Desc {
						return c > 0
					}
					return c < 0
				}
			}
			return false
		})
	}
	rows, err := r.limit(res.Rows, limit, offset)
	if err != nil {
		return nil, err
	}
	res.Rows = rows
	inferTypes(res)
	return res, nil
}

func compareNull(a, b Value) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	return compareValues(a, b)
}

// keyOf is a grouping key that treats values equal the way = does.
func keyOf(vals []Value) string {
	var b strings.Builder
	for _, v := range vals {
		switch x := v.(type) {
		case nil:
			b.WriteString("\x00N")
		case string:
			b.WriteString("\x00s")
			b.WriteString(strings.ToLower(strings.TrimRight(x, " ")))
		case []byte:
			b.WriteString("\x00b")
			b.Write(x)
		default:
			if rt, ok := toRat(x); ok {
				b.WriteString("\x00n")
				b.WriteString(rt.RatString())
			} else {
				b.WriteString("\x00?")
				b.WriteString(toText(x))
			}
		}
	}
	return b.String()
}

func distinctRows(rows [][]Value) [][]Value {
	seen := map[string]bool{}
	out := rows[:0:0]
	for _, row := range rows {
		k := keyOf(row)
		if !seen[k] {
			seen[k] = true
			out = append(out, row)
		}
	}
	return out
}

func (r *run) limit(rows [][]Value, limit, offset Expr) ([][]Value, error) {
	ev := &evaluator{run: r}
	if offset != nil {
		v, err := ev.eval(offset, &scope{})
		if err != nil {
			return nil, err
		}
		n, _ := toInt(v)
		if n >= int64(len(rows)) {
			return nil, nil
		}
		if n > 0 {
			rows = rows[n:]
		}
	}
	if limit != nil {
		v, err := ev.eval(limit, &scope{})
		if err != nil {
			return nil, err
		}
		n, _ := toInt(v)
		if n < 0 {
			n = 0
		}
		if n < int64(len(rows)) {
			rows = rows[:n]
		}
	}
	return rows, nil
}

// outCol is one column of the SELECT list after * is expanded.
type outCol struct {
	expr  Expr
	alias string // explicit AS name
	info  ColumnInfo
}

func (r *run) selectCore(sel *Select, outer *scope) (*Result, error) {
	ev := &evaluator{run: r}
	if res, ok, err := r.fastCount(sel); ok || err != nil {
		return res, err
	}
	combos, tmpls, err := r.from(sel, outer, ev)
	if err != nil {
		return nil, err
	}
	// WHERE
	if sel.Where != nil {
		kept := combos[:0]
		for _, sc := range combos {
			v, err := ev.eval(sel.Where, sc)
			if err != nil {
				return nil, err
			}
			if b, _ := truthy(v); b {
				kept = append(kept, sc)
			}
		}
		combos = kept
	}
	cols, err := r.expandItems(sel, tmpls)
	if err != nil {
		return nil, err
	}
	grouped := len(sel.GroupBy) > 0 || hasAggregate(sel.Having)
	for _, c := range cols {
		grouped = grouped || hasAggregate(c.expr)
	}
	for _, o := range sel.OrderBy {
		grouped = grouped || hasAggregate(o.Expr)
	}
	type unit struct {
		rep   *scope
		group []*scope
	}
	var units []unit
	nullScope := func() *scope {
		sc := &scope{outer: outer}
		for _, t := range tmpls {
			sc.rows = append(sc.rows, &boundRow{alias: t.alias, table: t.table})
		}
		return sc
	}
	if !grouped {
		for _, sc := range combos {
			units = append(units, unit{rep: sc})
		}
	} else if len(sel.GroupBy) == 0 {
		rep := nullScope()
		if len(combos) > 0 {
			rep = combos[0]
		}
		g := combos
		if g == nil {
			g = []*scope{}
		}
		units = append(units, unit{rep: rep, group: g})
	} else {
		gexprs := make([]Expr, len(sel.GroupBy))
		for i, g := range sel.GroupBy {
			gexprs[i] = resolveRef(g, cols, false)
		}
		index := map[string]int{}
		for _, sc := range combos {
			key := make([]Value, len(gexprs))
			for i, g := range gexprs {
				v, err := ev.eval(g, sc)
				if err != nil {
					return nil, err
				}
				key[i] = v
			}
			k := keyOf(key)
			if i, ok := index[k]; ok {
				units[i].group = append(units[i].group, sc)
				continue
			}
			index[k] = len(units)
			units = append(units, unit{rep: sc, group: []*scope{sc}})
		}
	}
	orderExprs := make([]Expr, len(sel.OrderBy))
	for i, o := range sel.OrderBy {
		orderExprs[i] = resolveRef(o.Expr, cols, true)
	}
	type outRow struct {
		vals []Value
		keys []Value
	}
	var out []outRow
	for _, u := range units {
		uev := &evaluator{run: r, group: u.group}
		if !grouped {
			uev.group = nil
		}
		vals := make([]Value, len(cols))
		names := make(map[string]Value, len(cols))
		for i, c := range cols {
			v, err := uev.eval(c.expr, u.rep)
			if err != nil {
				return nil, err
			}
			vals[i] = v
			names[c.info.Name] = v
		}
		sc := &scope{rows: u.rep.rows, outer: u.rep.outer, out: names}
		if sel.Having != nil {
			v, err := uev.eval(sel.Having, sc)
			if err != nil {
				return nil, err
			}
			if b, _ := truthy(v); !b {
				continue
			}
		}
		var keys []Value
		for _, o := range orderExprs {
			if p, isPos := o.(*posRef); isPos {
				keys = append(keys, vals[p.i])
				continue
			}
			v, err := uev.eval(o, sc)
			if err != nil {
				return nil, err
			}
			keys = append(keys, v)
		}
		out = append(out, outRow{vals, keys})
	}
	if sel.Distinct {
		seen := map[string]bool{}
		kept := out[:0]
		for _, o := range out {
			k := keyOf(o.vals)
			if !seen[k] {
				seen[k] = true
				kept = append(kept, o)
			}
		}
		out = kept
	}
	if len(sel.OrderBy) > 0 {
		sort.SliceStable(out, func(a, b int) bool {
			for i, o := range sel.OrderBy {
				c := compareNull(out[a].keys[i], out[b].keys[i])
				if c != 0 {
					if o.Desc {
						return c > 0
					}
					return c < 0
				}
			}
			return false
		})
	}
	rows := make([][]Value, len(out))
	for i, o := range out {
		rows[i] = o.vals
	}
	if rows, err = r.limit(rows, sel.Limit, sel.Offset); err != nil {
		return nil, err
	}
	res := &Result{Rows: rows}
	if res.Rows == nil {
		res.Rows = [][]Value{}
	}
	for _, c := range cols {
		res.Columns = append(res.Columns, c.info)
	}
	inferTypes(res)
	return res, nil
}

// posRef is ORDER BY 2 or ORDER BY alias: a column of the output.
type posRef struct{ i int }

func (*posRef) expr() {}

// resolveRef turns ORDER BY / GROUP BY 1 and select aliases into the select
// expression. For ORDER BY an alias wins over a table column, like MySQL; GROUP
// BY looks at table columns first, so only positions apply
func resolveRef(x Expr, cols []outCol, order bool) Expr {
	switch n := x.(type) {
	case *Lit:
		if i, ok := n.V.(int64); ok && i >= 1 && int(i) <= len(cols) {
			if order {
				return &posRef{int(i) - 1}
			}
			return cols[i-1].expr
		}
	case *Col:
		if n.Table == "" {
			for i, c := range cols {
				if c.alias != "" && strings.EqualFold(c.alias, n.Name) {
					if order {
						return &posRef{i}
					}
					if _, isCol := c.expr.(*Col); !isCol {
						return c.expr
					}
				}
			}
		}
	}
	return x
}

// fastCount answers SELECT COUNT(*) FROM t without reading documents.
func (r *run) fastCount(sel *Select) (*Result, bool, error) {
	if len(sel.From) != 1 || sel.From[0].Sub != nil || sel.Where != nil || len(sel.GroupBy) > 0 ||
		sel.Having != nil || len(sel.Items) != 1 || sel.Distinct || sel.Limit != nil || sel.Offset != nil {
		return nil, false, nil
	}
	f, isFunc := sel.Items[0].Expr.(*Func)
	if !isFunc || f.Name != "COUNT" || !f.Star {
		return nil, false, nil
	}
	t, err := r.table(sel.From[0].Name)
	if err != nil {
		return nil, false, err
	}
	var n int64
	if t.virtual {
		n = int64(len(t.virt))
	} else {
		n = int64(r.tx.CountDocs(t.Name))
	}
	name := sel.Items[0].Alias
	if name == "" {
		name = sel.Items[0].Text
	}
	return &Result{
		Columns: []ColumnInfo{{Name: name, Type: "BIGINT", Len: 21, NotNull: true}},
		Rows:    [][]Value{{n}},
	}, true, nil
}

func (r *run) expandItems(sel *Select, tmpls []*boundRow) ([]outCol, error) {
	var cols []outCol
	for _, it := range sel.Items {
		if it.Star {
			found := false
			for _, t := range tmpls {
				if it.StarTable != "" && !strings.EqualFold(it.StarTable, t.alias) {
					continue
				}
				found = true
				for _, c := range t.table.Columns {
					cols = append(cols, outCol{
						expr: &Col{Table: t.alias, Name: c.Name},
						info: columnInfo(c.Name, t, &c),
					})
				}
			}
			if !found {
				if it.StarTable != "" {
					return nil, sqlErr(1051, "42S02", "Unknown table '%s'", it.StarTable)
				}
				return nil, sqlErr(1096, "HY000", "No tables used")
			}
			continue
		}
		name := it.Alias
		if name == "" {
			if c, isCol := it.Expr.(*Col); isCol {
				name = c.Name
			} else {
				name = it.Text
			}
		}
		oc := outCol{expr: it.Expr, alias: it.Alias, info: ColumnInfo{Name: name}}
		if c, isCol := it.Expr.(*Col); isCol {
			for _, t := range tmpls {
				if c.Table != "" && !strings.EqualFold(c.Table, t.alias) {
					continue
				}
				if _, col := t.table.col(c.Name); col != nil {
					oc.info = columnInfo(name, t, col)
					oc.info.OrgName = col.Name
					break
				}
			}
		}
		cols = append(cols, oc)
	}
	return cols, nil
}

func columnInfo(name string, t *boundRow, c *Column) ColumnInfo {
	ci := ColumnInfo{
		Name: name, OrgName: c.Name, Table: t.alias, OrgTable: t.table.Name,
		Type: c.Type, Len: c.Len, Scale: c.Scale, Unsigned: c.Unsigned, NotNull: c.NotNull, AutoInc: c.AutoInc,
	}
	if t.table.inferred || t.table.virtual {
		ci.Table = t.alias
	}
	if len(t.table.PK) == 1 && strings.EqualFold(t.table.PK[0], c.Name) {
		ci.PK = true
	}
	for _, u := range t.table.Uniques {
		if len(u) == 1 && strings.EqualFold(u[0], c.Name) {
			ci.Unique = true
		}
	}
	return ci
}

// inferTypes fills in column types that are not known from a table, from the
// values in the rows
func inferTypes(res *Result) {
	for i := range res.Columns {
		c := &res.Columns[i]
		if c.Type != "" {
			continue
		}
		kind := ""
		mixed := false
		maxLen, scale := 0, 0
		for _, row := range res.Rows {
			v := row[i]
			if v == nil {
				continue
			}
			k := ""
			switch x := v.(type) {
			case int64:
				k = "BIGINT"
			case uint64:
				k = "UBIGINT"
			case float64:
				k = "DOUBLE"
			case Dec:
				k = "DECIMAL"
				if j := strings.IndexByte(string(x), '.'); j >= 0 && len(x)-j-1 > scale {
					scale = len(x) - j - 1
				}
			case []byte:
				k = "BLOB"
			default:
				k = "VARCHAR"
			}
			if l := len(toText(v)); l > maxLen {
				maxLen = l
			}
			if kind == "" {
				kind = k
			} else if kind != k {
				if (kind == "BIGINT" && k == "UBIGINT") || (kind == "UBIGINT" && k == "BIGINT") {
					kind = "DECIMAL"
				} else {
					mixed = true
				}
			}
		}
		switch {
		case mixed:
			c.Type, c.Len = "VARCHAR", maxLen
		case kind == "":
			c.Type = "NULL"
		case kind == "UBIGINT":
			c.Type, c.Unsigned, c.Len = "BIGINT", true, 20
		case kind == "BIGINT":
			c.Type, c.Len = "BIGINT", 21
		case kind == "DECIMAL":
			c.Type, c.Len, c.Scale = "DECIMAL", maxLen, scale
		case kind == "VARCHAR":
			c.Type, c.Len = "VARCHAR", maxLen
		default:
			c.Type = kind
		}
	}
}

// from

func (r *run) from(sel *Select, outer *scope, ev *evaluator) ([]*scope, []*boundRow, error) {
	combos := []*scope{{outer: outer}}
	var tmpls []*boundRow
	for i, ref := range sel.From {
		var where Expr
		if len(sel.From) == 1 {
			where = sel.Where
		} else {
			where = onlyAbout(sel.Where, refAlias(ref))
		}
		on := ref.On
		if len(ref.Using) > 0 {
			on = usingExpr(ref.Using, tmpls, refAlias(ref))
		}
		// a joined table with an index on the column ON compares is read per row
		// of the tables before it instead of in full
		var probe *joinProbe
		var pt *Table
		if i > 0 && ref.Sub == nil && ref.Join != "RIGHT" && where == nil {
			if t, err := r.table(ref.Name); err == nil && !t.virtual {
				pt = t
				probe = r.joinIndex(t, refAlias(ref), on)
			}
		}
		var t *Table
		var alias string
		var rows []*boundRow
		var err error
		if probe != nil {
			t, alias = pt, refAlias(ref)
		} else if t, alias, rows, err = r.source(ref, outer, where, ev); err != nil {
			return nil, nil, err
		}
		loaded := probe == nil
		rowsFor := func(sc *scope) ([]*boundRow, error) {
			if probe != nil {
				if got, ok := probe.rows(r, t, alias, sc, ev); ok {
					return got, nil
				}
			}
			if !loaded {
				if rows, err = r.loadRows(t, alias, nil, ev); err != nil {
					return nil, err
				}
				loaded = true
			}
			return rows, nil
		}
		tmpl := &boundRow{alias: alias, table: t}
		var next []*scope
		extend := func(sc *scope, row *boundRow) *scope {
			rs := make([]*boundRow, len(sc.rows), len(sc.rows)+1)
			copy(rs, sc.rows)
			return &scope{rows: append(rs, row), outer: outer}
		}
		match := func(sc *scope) (bool, error) {
			if on == nil {
				return true, nil
			}
			v, err := ev.eval(on, sc)
			if err != nil {
				return false, err
			}
			b, _ := truthy(v)
			return b, nil
		}
		switch {
		case i > 0 && ref.Join == "RIGHT":
			for _, row := range rows {
				hit := false
				for _, sc := range combos {
					nc := extend(sc, row)
					m, err := match(nc)
					if err != nil {
						return nil, nil, err
					}
					if m {
						hit = true
						next = append(next, nc)
					}
				}
				if !hit {
					nul := &scope{outer: outer}
					for _, t := range tmpls {
						nul.rows = append(nul.rows, &boundRow{alias: t.alias, table: t.table})
					}
					next = append(next, extend(nul, row))
				}
			}
		default:
			for _, sc := range combos {
				hit := false
				cand, err := rowsFor(sc)
				if err != nil {
					return nil, nil, err
				}
				for _, row := range cand {
					nc := extend(sc, row)
					m, err := match(nc)
					if err != nil {
						return nil, nil, err
					}
					if m {
						hit = true
						next = append(next, nc)
					}
				}
				if !hit && ref.Join == "LEFT" {
					next = append(next, extend(sc, &boundRow{alias: alias, table: t}))
				}
			}
		}
		combos = next
		tmpls = append(tmpls, tmpl)
	}
	return combos, tmpls, nil
}

// refAlias is the name a FROM entry goes by
func refAlias(ref TableRef) string {
	alias := ref.Alias
	if alias == "" {
		alias = ref.Name
		if i := strings.LastIndexByte(alias, '.'); i >= 0 {
			alias = alias[i+1:]
		}
	}
	return strings.ToLower(alias)
}

// onlyAbout keeps the AND parts of where that only use columns of alias (written
// as alias.col) and constants
func onlyAbout(where Expr, alias string) Expr {
	var out Expr
	for _, x := range splitAnd(where) {
		if !qualifiedOnly(x, alias) {
			continue
		}
		if out == nil {
			out = x
		} else {
			out = &Binary{Op: "AND", L: out, R: x}
		}
	}
	return out
}

func usingExpr(names []string, prev []*boundRow, alias string) Expr {
	var out Expr
	for _, n := range names {
		left := ""
		for _, t := range prev {
			if i, _ := t.table.col(n); i >= 0 {
				left = t.alias
				break
			}
		}
		eq := &Binary{Op: "=", L: &Col{Table: left, Name: n}, R: &Col{Table: alias, Name: n}}
		if out == nil {
			out = eq
		} else {
			out = &Binary{Op: "AND", L: out, R: eq}
		}
	}
	return out
}

// source loads the rows of one FROM entry. where, when given, may let it read
// only the documents a primary key lookup names
func (r *run) source(ref TableRef, outer *scope, where Expr, ev *evaluator) (*Table, string, []*boundRow, error) {
	if ref.Sub != nil {
		res, err := r.selectStmt(ref.Sub, nil)
		if err != nil {
			return nil, "", nil, err
		}
		alias := strings.ToLower(ref.Alias)
		t := &Table{Name: ref.Alias, virtual: true, virt: res.Rows}
		for _, c := range res.Columns {
			t.Columns = append(t.Columns, Column{Name: c.Name, Type: c.Type, Len: c.Len, Scale: c.Scale, Unsigned: c.Unsigned})
		}
		return t, alias, virtRows(t, alias), nil
	}
	t, err := r.table(ref.Name)
	if err != nil {
		return nil, "", nil, err
	}
	alias := ref.Alias
	if alias == "" {
		alias = ref.Name
		if i := strings.LastIndexByte(alias, '.'); i >= 0 {
			alias = alias[i+1:]
		}
	}
	alias = strings.ToLower(alias)
	if t.virtual {
		return t, alias, virtRows(t, alias), nil
	}
	rows, err := r.loadRows(t, alias, where, ev)
	return t, alias, rows, err
}

func virtRows(t *Table, alias string) []*boundRow {
	rows := make([]*boundRow, len(t.virt))
	for i, v := range t.virt {
		rows[i] = &boundRow{alias: alias, table: t, vals: v}
	}
	return rows
}

func (r *run) loadRows(t *Table, alias string, where Expr, ev *evaluator) ([]*boundRow, error) {
	ids, ok := r.pkLookup(t, alias, where, ev)
	if !ok {
		ids, ok = r.idxLookup(t, alias, where, ev)
	}
	if ok {
		var rows []*boundRow
		seen := map[string]bool{}
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			doc, err := r.tx.GetDoc(t.Name, id)
			if err != nil {
				continue
			}
			rows = append(rows, rowFromDoc(t, alias, id, doc))
		}
		return rows, nil
	}
	var rows []*boundRow
	err := r.tx.ScanDocs(t.Name, func(id string, doc map[string]any) bool {
		rows = append(rows, rowFromDoc(t, alias, id, doc))
		return true
	})
	return rows, err
}

func rowFromDoc(t *Table, alias, id string, doc map[string]any) *boundRow {
	vals := make([]Value, len(t.Columns))
	for i := range t.Columns {
		c := &t.Columns[i]
		if t.inferred && c.Name == "_id" {
			vals[i] = id
			continue
		}
		v, present := doc[c.Name]
		if !present {
			for k, x := range doc {
				if strings.EqualFold(k, c.Name) {
					v = x
					break
				}
			}
		}
		vals[i] = fromDoc(v, c)
	}
	return &boundRow{alias: alias, table: t, vals: vals, id: id, doc: doc}
}

// pkLookup finds the document ids a WHERE clause pins down through the primary
// key: pk = ?, pk IN (...), or every part of a composite key
func (r *run) pkLookup(t *Table, alias string, where Expr, ev *evaluator) ([]string, bool) {
	if where == nil || len(t.PK) == 0 {
		return nil, false
	}
	var conj []Expr
	var split func(x Expr)
	split = func(x Expr) {
		if b, isBin := x.(*Binary); isBin && b.Op == "AND" {
			split(b.L)
			split(b.R)
			return
		}
		conj = append(conj, x)
	}
	split(where)
	isPK := func(x Expr, name string) bool {
		c, isCol := x.(*Col)
		return isCol && strings.EqualFold(c.Name, name) && (c.Table == "" || strings.EqualFold(c.Table, alias))
	}
	isConst := func(x Expr) bool {
		switch x.(type) {
		case *Lit, *Param:
			return true
		}
		return false
	}
	// constVal turns a constant into the id part it selects. state 1 means it
	// matches no row (NULL), state 2 that only a scan can tell
	constVal := func(x Expr, col *Column) (string, int) {
		v, err := ev.eval(x, &scope{})
		if err != nil {
			return "", 2
		}
		if v == nil {
			return "", 1
		}
		if t.inferred {
			switch v.(type) {
			case string, int64, uint64:
				return idText(v), 0
			}
			return "", 2
		}
		if col.isText() {
			s, isStr := v.(string)
			if !isStr {
				return "", 2
			}
			return keyPart(s, col), 0
		}
		if !col.isInt() {
			return "", 2
		}
		switch n := v.(type) {
		case int64, uint64:
		case float64:
			if n != float64(int64(n)) {
				return "", 2
			}
			v = int64(n)
		case string:
			iv, okInt := parseIntExact(strings.TrimSpace(n))
			if !okInt {
				return "", 2
			}
			v = iv
		default:
			return "", 2
		}
		return idText(v), 0
	}
	if len(t.PK) == 1 {
		_, col := t.col(t.PK[0])
		if col == nil {
			return nil, false
		}
		for _, x := range conj {
			switch n := x.(type) {
			case *Binary:
				if n.Op != "=" {
					continue
				}
				var k Expr
				if isPK(n.L, t.PK[0]) && isConst(n.R) {
					k = n.R
				} else if isPK(n.R, t.PK[0]) && isConst(n.L) {
					k = n.L
				} else {
					continue
				}
				id, st := constVal(k, col)
				switch st {
				case 1:
					return nil, true
				case 2:
					continue
				}
				return []string{id}, true
			case *InExpr:
				if n.Not || n.Sub != nil || !isPK(n.X, t.PK[0]) {
					continue
				}
				var ids []string
				usable := true
				for _, e := range n.List {
					if !isConst(e) {
						usable = false
						break
					}
					id, st := constVal(e, col)
					if st == 2 {
						usable = false
						break
					}
					if st == 0 {
						ids = append(ids, id)
					}
				}
				if usable {
					return ids, true
				}
			}
		}
		return nil, false
	}
	parts := make([]string, len(t.PK))
	for i, name := range t.PK {
		_, col := t.col(name)
		if col == nil {
			return nil, false
		}
		found := false
		for _, x := range conj {
			n, isBin := x.(*Binary)
			if !isBin || n.Op != "=" {
				continue
			}
			var k Expr
			if isPK(n.L, name) && isConst(n.R) {
				k = n.R
			} else if isPK(n.R, name) && isConst(n.L) {
				k = n.L
			} else {
				continue
			}
			id, st := constVal(k, col)
			if st == 1 {
				return nil, true
			}
			if st == 2 {
				continue
			}
			parts[i], found = id, true
			break
		}
		if !found {
			return nil, false
		}
	}
	return []string{strings.Join(parts, ":")}, true
}

// keyPart is how a text key value appears in a document id. Text keys compare
// without case and trailing spaces, so the id is folded the same way and 'ABC'
// and 'abc' are the same key, as in MySQL
func keyPart(s string, c *Column) string {
	if c != nil && c.isText() && c.Name != "_id" {
		return strings.ToLower(strings.TrimRight(s, " "))
	}
	return s
}

// docID is the document id for a row of a table with a primary key.
func docID(t *Table, vals []Value) (string, error) {
	parts := make([]string, len(t.PK))
	for i, name := range t.PK {
		j, c := t.col(name)
		if j < 0 {
			return "", sqlErr(1072, "42000", "Key column '%s' doesn't exist in table", name)
		}
		if vals[j] == nil {
			return "", sqlErr(1364, "HY000", "Field '%s' doesn't have a default value", c.Name)
		}
		parts[i] = keyPart(idText(vals[j]), c)
	}
	return strings.Join(parts, ":"), nil
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
