package sql

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/ItsJeDevLucas/duodb/db"
)

func newDocID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// parseExprText parses a single expression, such as a column DEFAULT (expr)
func parseExprText(src string) (Expr, error) {
	toks, err := lex(src)
	if err != nil {
		return nil, err
	}
	p := &parser{src: src, toks: toks}
	return p.expr()
}

// defaultOf is the value a column gets when an INSERT does not set it.
func (r *run) defaultOf(c *Column) (Value, error) {
	if c.Default == nil {
		if !c.NotNull || c.AutoInc {
			return nil, nil
		}
		// no default on a NOT NULL column: use the type's zero value, the way
		// MySQL does outside strict mode, so older scripts keep working
		switch {
		case c.isInt(), c.Type == "BIT":
			return int64(0), nil
		case c.Type == "DECIMAL":
			return toDec(int64(0), c.Scale), nil
		case c.Type == "FLOAT", c.Type == "DOUBLE":
			return float64(0), nil
		case c.Type == "DATETIME", c.Type == "TIMESTAMP":
			return "0000-00-00 00:00:00", nil
		case c.Type == "DATE":
			return "0000-00-00", nil
		case c.Type == "JSON":
			return nil, sqlErr(1364, "HY000", "Field '%s' doesn't have a default value", c.Name)
		case c.isBinary():
			return []byte{}, nil
		case len(c.Enum) > 0 && c.Type == "ENUM":
			return c.Enum[0], nil
		}
		return "", nil
	}
	d := *c.Default
	switch strings.ToUpper(d) {
	case "NULL":
		return nil, nil
	case "TRUE":
		return int64(1), nil
	case "FALSE":
		return int64(0), nil
	case "CURRENT_TIMESTAMP":
		return r.sess.now().Format(dateTimeFmt), nil
	case "CURRENT_DATE":
		return r.sess.now().Format("2006-01-02"), nil
	}
	x, err := parseExprText(d)
	if err != nil {
		return nil, fmt.Errorf("bad default for column %s: %w", c.Name, err)
	}
	ev := &evaluator{run: r}
	return ev.eval(x, &scope{})
}

// unique keys

func uniqueKey(t *Table, cols []string, vals []Value) (string, bool) {
	kv := make([]Value, len(cols))
	for i, n := range cols {
		j, _ := t.col(n)
		if j < 0 || j >= len(vals) || vals[j] == nil {
			return "", false // NULLs never collide
		}
		kv[i] = vals[j]
	}
	return keyOf(kv), true
}

func (r *run) uniqueIndex(t *Table, k int) (map[string]string, error) {
	name := strings.ToLower(t.Name) + "\x00" + strconv.Itoa(k)
	if m, ok := r.uniq[name]; ok {
		return m, nil
	}
	m := map[string]string{}
	err := r.tx.ScanDocs(t.Name, func(id string, doc map[string]any) bool {
		row := rowFromDoc(t, "", id, doc)
		if key, ok := uniqueKey(t, t.Uniques[k], row.vals); ok {
			m[key] = id
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	if r.uniq == nil {
		r.uniq = map[string]map[string]string{}
	}
	r.uniq[name] = m
	return m, nil
}

// conflicts lists the ids of other rows that share a unique key with vals, and
// the name of the first key that collides. Only keys in check are looked at; nil
// means all. Building a key's index reads the whole table, so callers skip keys
// whose values did not change
func (r *run) uniqueConflicts(t *Table, vals []Value, self string, check func(cols []string) bool) ([]string, string, error) {
	var ids []string
	keyName := ""
	for k, cols := range t.Uniques {
		if check != nil && !check(cols) {
			continue
		}
		key, ok := uniqueKey(t, cols, vals)
		if !ok {
			continue
		}
		if cand, indexed := r.uniqueCandidates(t, cols, vals); indexed {
			for _, id := range cand {
				if id == self {
					continue
				}
				doc, err := r.tx.GetDoc(t.Name, id)
				if err != nil {
					continue
				}
				if k2, ok := uniqueKey(t, cols, rowFromDoc(t, "", id, doc).vals); ok && k2 == key {
					ids = append(ids, id)
					if keyName == "" {
						keyName = cols[0]
					}
					break
				}
			}
			continue
		}
		m, err := r.uniqueIndex(t, k)
		if err != nil {
			return nil, "", err
		}
		if id, hit := m[key]; hit && id != self {
			ids = append(ids, id)
			if keyName == "" {
				keyName = cols[0]
			}
		}
	}
	return ids, keyName, nil
}

func (r *run) uniqueUpdate(t *Table, id string, old, vals []Value) {
	for k, cols := range t.Uniques {
		m := r.uniq[strings.ToLower(t.Name)+"\x00"+strconv.Itoa(k)]
		if m == nil {
			continue
		}
		if old != nil {
			if key, ok := uniqueKey(t, cols, old); ok && m[key] == id {
				delete(m, key)
			}
		}
		if vals != nil {
			if key, ok := uniqueKey(t, cols, vals); ok {
				m[key] = id
			}
		}
	}
}

func dupValue(t *Table, cols []string, vals []Value) string {
	var parts []string
	for _, n := range cols {
		if j, _ := t.col(n); j >= 0 && j < len(vals) {
			parts = append(parts, toText(vals[j]))
		}
	}
	return strings.Join(parts, "-")
}

// writing rows

// rowID is the document id for vals: the primary key, the _id column of a plain
// collection, the id the row already has, or a new one
func (r *run) rowID(t *Table, vals []Value, old string) (string, error) {
	if t.inferred {
		if j, _ := t.col("_id"); j >= 0 && vals[j] != nil && toText(vals[j]) != "" {
			return idText(vals[j]), nil
		}
		if old != "" {
			return old, nil
		}
		id := newDocID()
		if j, _ := t.col("_id"); j >= 0 {
			vals[j] = id
		}
		return id, nil
	}
	if len(t.PK) > 0 {
		return docID(t, vals)
	}
	if old != "" {
		return old, nil
	}
	for {
		t.RowID++
		id := strconv.FormatInt(t.RowID, 10)
		if _, err := r.tx.GetDoc(t.Name, id); errors.Is(err, db.ErrNotFound) {
			return id, nil
		}
	}
}

func (r *run) exists(t *Table, id string) bool {
	_, err := r.tx.GetDoc(t.Name, id)
	return err == nil
}

// writeRow stores vals under id, keeping document fields that are not columns of
// the table
func (r *run) writeRow(t *Table, id string, base map[string]any, vals []Value) error {
	doc := make(db.Document, len(t.Columns)+len(base))
	for k, v := range base {
		doc[k] = v
	}
	for i := range t.Columns {
		c := &t.Columns[i]
		if t.inferred && c.Name == "_id" {
			continue
		}
		for k := range doc {
			if k != c.Name && strings.EqualFold(k, c.Name) {
				delete(doc, k)
			}
		}
		if i >= len(vals) || vals[i] == nil {
			delete(doc, c.Name)
			continue
		}
		doc[c.Name] = toDoc(vals[i], c)
	}
	delete(doc, "_id")
	return r.tx.Upsert(t.Name, id, doc)
}

// prepareValues checks NOT NULL and converts values to the column types
func prepareValues(t *Table, vals []Value, explicit []bool) error {
	for i := range t.Columns {
		c := &t.Columns[i]
		v, err := coerceWrite(vals[i], c)
		if err != nil {
			return err
		}
		if c.Type == "ENUM" && v != nil && len(c.Enum) > 0 {
			s := toText(v)
			okEnum := false
			for _, e := range c.Enum {
				if strings.EqualFold(e, s) {
					v, okEnum = e, true
					break
				}
			}
			if n, isInt := toInt(v); !okEnum && isInt && n >= 1 && int(n) <= len(c.Enum) && isInteger(vals[i]) {
				v, okEnum = c.Enum[n-1], true
			}
			if !okEnum {
				return sqlErr(1265, "01000", "Data truncated for column '%s'", c.Name)
			}
		}
		if v == nil && c.NotNull && !c.AutoInc && !(t.inferred && c.Name == "_id") {
			if explicit == nil || explicit[i] {
				return errNotNull(c.Name)
			}
		}
		vals[i] = v
	}
	return nil
}

func autoIncCol(t *Table) int {
	for i := range t.Columns {
		if t.Columns[i].AutoInc {
			return i
		}
	}
	return -1
}

func (r *run) nextAutoInc(t *Table, ai int) (int64, error) {
	if t.AutoInc <= 0 {
		var max int64
		err := r.tx.ScanDocs(t.Name, func(id string, doc map[string]any) bool {
			if n, ok := toInt(fromDocUntyped(doc[t.Columns[ai].Name])); ok && n > max {
				max = n
			}
			return true
		})
		if err != nil {
			return 0, err
		}
		t.AutoInc = max + 1
	}
	n := t.AutoInc
	t.AutoInc++
	return n, nil
}

// insert

func (r *run) insert(n *Insert) (*Result, error) {
	t, err := r.table(n.Table)
	if err != nil {
		return nil, err
	}
	if t.virtual {
		return nil, sqlErr(1142, "42000", "INSERT command denied for table '%s'", n.Table)
	}
	alias := strings.ToLower(n.Table)
	if i := strings.LastIndexByte(alias, '.'); i >= 0 {
		alias = alias[i+1:]
	}
	// column positions
	var pos []int
	if len(n.Cols) == 0 {
		for i := range t.Columns {
			pos = append(pos, i)
		}
	} else {
		for _, name := range n.Cols {
			j, _ := t.col(name)
			if j < 0 {
				if !t.inferred {
					return nil, sqlErr(1054, "42S22", "Unknown column '%s' in 'field list'", name)
				}
				t.Columns = append(t.Columns, Column{Name: name})
				j = len(t.Columns) - 1
			}
			pos = append(pos, j)
		}
	}
	// source rows
	ev := &evaluator{run: r}
	var src [][]Value
	if n.Select != nil {
		res, err := r.selectStmt(n.Select, nil)
		if err != nil {
			return nil, err
		}
		src = res.Rows
	}
	count := len(n.Rows)
	if n.Select != nil {
		count = len(src)
	}
	res := &Result{}
	ai := autoIncCol(t)
	var firstGen, lastExplicit uint64
	metaDirty := false
	for ri := 0; ri < count; ri++ {
		vals := make([]Value, len(t.Columns))
		explicit := make([]bool, len(t.Columns))
		given := make([]bool, len(t.Columns))
		if n.Select != nil {
			if len(src[ri]) != len(pos) {
				return nil, sqlErr(1136, "21S01", "Column count doesn't match value count at row %d", ri+1)
			}
			for k, j := range pos {
				vals[j], given[j], explicit[j] = src[ri][k], true, true
			}
		} else {
			row := n.Rows[ri]
			if len(row) != len(pos) {
				return nil, sqlErr(1136, "21S01", "Column count doesn't match value count at row %d", ri+1)
			}
			// later expressions may refer to columns set earlier in the row
			cur := &boundRow{alias: alias, table: t, vals: vals}
			sc := &scope{rows: []*boundRow{cur}}
			for k, j := range pos {
				if _, isDef := row[k].(*Default); isDef {
					continue
				}
				v, err := ev.eval(row[k], sc)
				if err != nil {
					return nil, err
				}
				vals[j], given[j], explicit[j] = v, true, true
			}
		}
		for j := range t.Columns {
			if !given[j] && !(t.inferred && t.Columns[j].Name == "_id") {
				d, err := r.defaultOf(&t.Columns[j])
				if err != nil {
					return nil, err
				}
				vals[j] = d
			}
		}
		generated := false
		if ai >= 0 {
			if v := vals[ai]; v == nil || isZero(v) {
				generated = true
				id, err := r.nextAutoInc(t, ai)
				if err != nil {
					return nil, err
				}
				// skip ids that are taken, for tables whose counter is behind
				for len(t.PK) == 1 && strings.EqualFold(t.PK[0], t.Columns[ai].Name) && r.exists(t, strconv.FormatInt(id, 10)) {
					if id, err = r.nextAutoInc(t, ai); err != nil {
						return nil, err
					}
				}
				vals[ai] = id
				if firstGen == 0 {
					firstGen = uint64(id)
				}
				metaDirty = true
			} else if x, okInt := toInt(v); okInt {
				lastExplicit = uint64(x)
				if x >= t.AutoInc && t.AutoInc > 0 {
					t.AutoInc = x + 1
					metaDirty = true
				}
			}
		}
		if err := prepareValues(t, vals, explicit); err != nil {
			if n.Ignore {
				continue
			}
			return nil, err
		}
		before := t.RowID
		id, err := r.rowID(t, vals, "")
		if err != nil {
			return nil, err
		}
		if t.RowID != before {
			metaDirty = true
		}
		// conflicts with the primary key and unique keys
		var conflicts []string
		keyName := ""
		if r.exists(t, id) {
			conflicts = append(conflicts, id)
			keyName = "PRIMARY"
		}
		// a freshly generated AUTO_INCREMENT value cannot collide, so its unique
		// key needs no check (and no full read of the table)
		uids, ukey, err := r.uniqueConflicts(t, vals, "", func(cols []string) bool {
			return !(generated && len(cols) == 1 && strings.EqualFold(cols[0], t.Columns[ai].Name))
		})
		if err != nil {
			return nil, err
		}
		for _, u := range uids {
			if u != id {
				conflicts = append(conflicts, u)
			}
		}
		if keyName == "" {
			keyName = ukey
		}
		if len(conflicts) > 0 {
			switch {
			case n.Replace:
				for _, cid := range conflicts {
					doc, err := r.tx.GetDoc(t.Name, cid)
					if err == nil {
						old := rowFromDoc(t, alias, cid, doc)
						r.uniqueUpdate(t, cid, old.vals, nil)
					}
					_ = r.tx.DeleteDoc(t.Name, cid)
					res.Affected++
				}
			case len(n.OnDup) > 0:
				changed, err := r.onDuplicate(n, t, alias, conflicts[0], vals)
				if err != nil {
					return nil, err
				}
				if changed {
					res.Affected += 2
					res.Matched += 2
				} else {
					res.Matched++
				}
				continue
			case n.Ignore:
				res.Warnings++
				continue
			default:
				key := t.PK
				if keyName != "PRIMARY" {
					for _, u := range t.Uniques {
						if u[0] == keyName {
							key = u
						}
					}
				}
				return nil, errDup(dupValue(t, key, vals), keyName)
			}
		}
		if err := r.writeRow(t, id, nil, vals); err != nil {
			return nil, err
		}
		r.uniqueUpdate(t, id, nil, vals)
		res.Affected++
		res.Matched++
	}
	if metaDirty && !t.inferred {
		if err := saveTable(r.tx, t); err != nil {
			return nil, err
		}
	}
	if firstGen != 0 {
		r.sess.LastInsertID = firstGen
		res.InsertID = firstGen
	} else {
		res.InsertID = lastExplicit
	}
	if count > 1 {
		res.Info = fmt.Sprintf("Records: %d  Duplicates: %d  Warnings: %d", count, uint64(count)-min(res.Affected, uint64(count)), res.Warnings)
	}
	return res, nil
}

func isZero(v Value) bool {
	switch x := v.(type) {
	case int64:
		return x == 0
	case uint64:
		return x == 0
	case float64:
		return x == 0
	case Dec:
		r, _ := toRat(x)
		return r != nil && r.Sign() == 0
	case string:
		return strings.TrimSpace(x) == "0"
	}
	return false
}

// onDuplicate applies ON DUPLICATE KEY UPDATE to the row with id.
func (r *run) onDuplicate(n *Insert, t *Table, alias, id string, newVals []Value) (bool, error) {
	doc, err := r.tx.GetDoc(t.Name, id)
	if err != nil {
		return false, err
	}
	row := rowFromDoc(t, alias, id, doc)
	values := map[string]Value{}
	for i, c := range t.Columns {
		values[c.Name] = newVals[i]
	}
	ev := &evaluator{run: r, values: values}
	sc := &scope{rows: []*boundRow{row}}
	if n.Alias != "" {
		sc.rows = append(sc.rows, &boundRow{alias: strings.ToLower(n.Alias), table: t, vals: newVals})
	}
	return r.applySet(t, row, n.OnDup, ev, sc)
}

// applySet runs SET assignments on row and stores it if anything changed
func (r *run) applySet(t *Table, row *boundRow, set []Assign, ev *evaluator, sc *scope) (bool, error) {
	old := row.vals
	vals := make([]Value, len(t.Columns))
	copy(vals, old)
	row.vals = vals // later assignments see earlier ones, like MySQL
	assigned := make([]bool, len(t.Columns))
	for _, a := range set {
		name := a.Col
		if i := strings.LastIndexByte(name, '.'); i >= 0 {
			name = name[i+1:]
		}
		j, c := t.col(name)
		if j < 0 {
			if !t.inferred {
				row.vals = old
				return false, sqlErr(1054, "42S22", "Unknown column '%s' in 'field list'", a.Col)
			}
			t.Columns = append(t.Columns, Column{Name: name})
			vals = append(vals, nil)
			assigned = append(assigned, false)
			row.vals = vals
			j, c = len(t.Columns)-1, &t.Columns[len(t.Columns)-1]
		}
		var v Value
		if _, isDef := a.Expr.(*Default); isDef {
			d, err := r.defaultOf(c)
			if err != nil {
				row.vals = old
				return false, err
			}
			v = d
		} else {
			x, err := ev.eval(a.Expr, sc)
			if err != nil {
				row.vals = old
				return false, err
			}
			v = x
		}
		cv, err := coerceWrite(v, c)
		if err != nil {
			row.vals = old
			return false, err
		}
		vals[j] = cv
		assigned[j] = true
	}
	row.vals = old
	changed := false
	for i := range vals {
		var o Value
		if i < len(old) {
			o = old[i]
		}
		if !sameValue(o, vals[i]) {
			changed = true
			break
		}
	}
	if !changed {
		return false, nil
	}
	for i := range t.Columns {
		if t.Columns[i].OnUpdate && !assigned[i] {
			vals[i] = r.sess.now().Format(dateTimeFmt)
		}
	}
	if err := prepareValues(t, vals, assigned); err != nil {
		return false, err
	}
	return true, r.storeRow(t, row, vals)
}

func sameValue(a, b Value) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if isNumeric(a) && isNumeric(b) {
		return compareValues(a, b) == 0
	}
	return toText(a) == toText(b)
}

// storeRow writes new values for an existing row, moving it if its primary key
// changed
func (r *run) storeRow(t *Table, row *boundRow, vals []Value) error {
	id, err := r.rowID(t, vals, row.id)
	if err != nil {
		return err
	}
	if id != row.id && r.exists(t, id) {
		return errDup(dupValue(t, t.PK, vals), "PRIMARY")
	}
	changedKey := func(cols []string) bool {
		for _, n := range cols {
			if j, _ := t.col(n); j >= 0 && j < len(vals) {
				var o Value
				if j < len(row.vals) {
					o = row.vals[j]
				}
				if !sameValue(o, vals[j]) {
					return true
				}
			}
		}
		return false
	}
	if ids, key, err := r.uniqueConflicts(t, vals, row.id, changedKey); err != nil {
		return err
	} else if len(ids) > 0 {
		for _, u := range t.Uniques {
			if u[0] == key {
				return errDup(dupValue(t, u, vals), key)
			}
		}
	}
	if id != row.id {
		if err := r.tx.DeleteDoc(t.Name, row.id); err != nil {
			return err
		}
	}
	if err := r.writeRow(t, id, row.doc, vals); err != nil {
		return err
	}
	r.uniqueUpdate(t, row.id, row.vals, nil)
	r.uniqueUpdate(t, id, nil, vals)
	return nil
}

// UPDATE and DELETE

// targetRows finds the rows an UPDATE or DELETE works on.
func (r *run) targetRows(t *Table, alias string, where Expr, order []OrderItem, limit Expr) ([]*boundRow, error) {
	ev := &evaluator{run: r}
	rows, err := r.loadRows(t, alias, where, ev)
	if err != nil {
		return nil, err
	}
	if where != nil {
		kept := rows[:0]
		for _, row := range rows {
			v, err := ev.eval(where, &scope{rows: []*boundRow{row}})
			if err != nil {
				return nil, err
			}
			if b, _ := truthy(v); b {
				kept = append(kept, row)
			}
		}
		rows = kept
	}
	if len(order) > 0 {
		keys := make([][]Value, len(rows))
		for i, row := range rows {
			for _, o := range order {
				v, err := ev.eval(o.Expr, &scope{rows: []*boundRow{row}})
				if err != nil {
					return nil, err
				}
				keys[i] = append(keys[i], v)
			}
		}
		idx := make([]int, len(rows))
		for i := range idx {
			idx[i] = i
		}
		sort.SliceStable(idx, func(a, b int) bool {
			for k, o := range order {
				c := compareNull(keys[idx[a]][k], keys[idx[b]][k])
				if c != 0 {
					if o.Desc {
						return c > 0
					}
					return c < 0
				}
			}
			return false
		})
		sorted := make([]*boundRow, len(rows))
		for i, j := range idx {
			sorted[i] = rows[j]
		}
		rows = sorted
	}
	if limit != nil {
		v, err := ev.eval(limit, &scope{})
		if err != nil {
			return nil, err
		}
		if n, _ := toInt(v); n >= 0 && n < int64(len(rows)) {
			rows = rows[:n]
		}
	}
	return rows, nil
}

func (r *run) update(n *Update) (*Result, error) {
	t, err := r.table(n.Table)
	if err != nil {
		return nil, err
	}
	if t.virtual {
		return nil, sqlErr(1142, "42000", "UPDATE command denied for table '%s'", n.Table)
	}
	alias := n.Alias
	if alias == "" {
		alias = n.Table
		if i := strings.LastIndexByte(alias, '.'); i >= 0 {
			alias = alias[i+1:]
		}
	}
	alias = strings.ToLower(alias)
	rows, err := r.targetRows(t, alias, n.Where, n.OrderBy, n.Limit)
	if err != nil {
		return nil, err
	}
	res := &Result{}
	ev := &evaluator{run: r}
	for _, row := range rows {
		changed, err := r.applySet(t, row, n.Set, ev, &scope{rows: []*boundRow{row}})
		if err != nil {
			return nil, err
		}
		res.Matched++
		if changed {
			res.Affected++
		}
	}
	res.Info = fmt.Sprintf("Rows matched: %d  Changed: %d  Warnings: 0", res.Matched, res.Affected)
	return res, nil
}

func (r *run) delete(n *Delete) (*Result, error) {
	t, err := r.table(n.Table)
	if err != nil {
		return nil, err
	}
	if t.virtual {
		return nil, sqlErr(1142, "42000", "DELETE command denied for table '%s'", n.Table)
	}
	alias := n.Table
	if i := strings.LastIndexByte(alias, '.'); i >= 0 {
		alias = alias[i+1:]
	}
	rows, err := r.targetRows(t, strings.ToLower(alias), n.Where, n.OrderBy, n.Limit)
	if err != nil {
		return nil, err
	}
	res := &Result{}
	for _, row := range rows {
		if err := r.tx.DeleteDoc(t.Name, row.id); err != nil && !errors.Is(err, db.ErrNotFound) {
			return nil, err
		}
		r.uniqueUpdate(t, row.id, row.vals, nil)
		res.Affected++
	}
	res.Matched = res.Affected
	return res, nil
}
