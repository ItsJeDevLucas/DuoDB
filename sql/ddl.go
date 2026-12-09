package sql

import (
	"strings"

	"github.com/ItsJeDevLucas/duodb/db"
)

func baseName(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[i+1:]
	}
	return name
}

func validateTable(t *Table) error {
	seen := map[string]bool{}
	for _, c := range t.Columns {
		k := strings.ToLower(c.Name)
		if seen[k] {
			return sqlErr(1060, "42S21", "Duplicate column name '%s'", c.Name)
		}
		seen[k] = true
	}
	for _, k := range t.PK {
		if !seen[strings.ToLower(k)] {
			return sqlErr(1072, "42000", "Key column '%s' doesn't exist in table", k)
		}
	}
	for _, u := range t.Uniques {
		for _, k := range u {
			if !seen[strings.ToLower(k)] {
				return sqlErr(1072, "42000", "Key column '%s' doesn't exist in table", k)
			}
		}
	}
	names := map[string]bool{}
	for _, ix := range t.Indexes {
		if names[strings.ToLower(ix.Name)] {
			return sqlErr(1061, "42000", "Duplicate key name '%s'", ix.Name)
		}
		names[strings.ToLower(ix.Name)] = true
		for _, k := range ix.Cols {
			if !seen[strings.ToLower(k)] {
				return sqlErr(1072, "42000", "Key column '%s' doesn't exist in table", k)
			}
		}
	}
	for i := range t.Columns {
		for _, k := range t.PK {
			if strings.EqualFold(k, t.Columns[i].Name) {
				t.Columns[i].NotNull = true
			}
		}
	}
	return nil
}

func (r *run) createTable(n *CreateTable) (*Result, error) {
	t := n.Table
	name := baseName(t.Name)
	if n.Like != "" {
		src, err := r.table(n.Like)
		if err != nil {
			return nil, err
		}
		c := cloneTable(src)
		t = &Table{Columns: c.Columns, PK: c.PK, Uniques: c.Uniques, Indexes: c.Indexes, Comment: src.Comment}
		if src.inferred {
			t.Columns = t.Columns[1:]
			t.PK = nil
		}
	}
	coll := resolveName(r.tx, name)
	if err := validateTable(t); err != nil {
		return nil, err
	}
	if r.tx.HasCollection(coll) {
		existing, err := loadTable(r.tx, coll)
		if err != nil {
			return nil, err
		}
		if !n.IfNotExists {
			return nil, sqlErr(1050, "42S01", "Table '%s' already exists", name)
		}
		if existing != nil {
			return &Result{Warnings: 1}, nil
		}
		// a collection without a table definition, for example from an import or
		// the document API: CREATE TABLE IF NOT EXISTS gives it this definition,
		// so the columns get their types
		t.Name = coll
		if err := r.rekey(t); err != nil {
			return nil, err
		}
		if err := saveTable(r.tx, t); err != nil {
			return nil, err
		}
		r.forget(coll)
		return ok(), nil
	}
	if err := r.tx.CreateCollection(name); err != nil {
		return nil, sqlErr(1103, "42000", "Incorrect table name '%s'", name)
	}
	t.Name = name
	if t.AutoInc <= 0 {
		t.AutoInc = 1
	}
	if err := saveTable(r.tx, t); err != nil {
		return nil, err
	}
	r.forget(name)
	return ok(), nil
}

// rekey moves documents so their ids match the table's primary key.
func (r *run) rekey(t *Table) error {
	if len(t.PK) == 0 {
		return nil
	}
	type move struct {
		from, to string
		doc      map[string]any
	}
	var moves []move
	ids := map[string]string{}
	var dupErr error
	err := r.tx.ScanDocs(t.Name, func(id string, doc map[string]any) bool {
		row := rowFromDoc(t, "", id, doc)
		to, err := docID(t, row.vals)
		if err != nil {
			return true // a row without a key keeps its id
		}
		if prev, seen := ids[to]; seen {
			dupErr = errDup(dupValue(t, t.PK, row.vals), "PRIMARY")
			_ = prev
			return false
		}
		ids[to] = id
		if to != id {
			moves = append(moves, move{id, to, doc})
		}
		return true
	})
	if err != nil {
		return err
	}
	if dupErr != nil {
		return dupErr
	}
	for _, m := range moves {
		if err := r.tx.DeleteDoc(t.Name, m.from); err != nil {
			return err
		}
	}
	for _, m := range moves {
		delete(m.doc, "_id")
		if err := r.tx.Upsert(t.Name, m.to, m.doc); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) dropTable(n *DropTable) (*Result, error) {
	res := ok()
	for _, name := range n.Names {
		coll := resolveName(r.tx, baseName(name))
		if !r.tx.HasCollection(coll) {
			if n.IfExists {
				res.Warnings++
				continue
			}
			return nil, sqlErr(1051, "42S02", "Unknown table '%s.%s'", r.sess.dbName(), baseName(name))
		}
		if err := r.tx.DropCollectionTx(coll); err != nil {
			return nil, err
		}
		r.forget(coll)
	}
	return res, nil
}

func (r *run) truncate(n *Truncate) (*Result, error) {
	t, err := r.table(n.Table)
	if err != nil {
		return nil, err
	}
	if t.virtual {
		return nil, sqlErr(1142, "42000", "DROP command denied for table '%s'", n.Table)
	}
	r.tx.TruncateCollection(t.Name)
	if !t.inferred {
		t.AutoInc, t.RowID = 1, 0
		if err := saveTable(r.tx, t); err != nil {
			return nil, err
		}
	}
	r.forget(t.Name)
	return ok(), nil
}

// rewrite calls fn for every document of t and stores what it returns.
func (r *run) rewrite(t *Table, fn func(id string, doc map[string]any) error) error {
	type item struct {
		id  string
		doc map[string]any
	}
	var all []item
	if err := r.tx.ScanDocs(t.Name, func(id string, doc map[string]any) bool {
		all = append(all, item{id, doc})
		return true
	}); err != nil {
		return err
	}
	for _, it := range all {
		if err := fn(it.id, it.doc); err != nil {
			return err
		}
		delete(it.doc, "_id")
		if err := r.tx.Upsert(t.Name, it.id, db.Document(it.doc)); err != nil {
			return err
		}
	}
	return nil
}

func renameKeys(keys []string, from, to string) {
	for i, k := range keys {
		if strings.EqualFold(k, from) {
			keys[i] = to
		}
	}
}

func dropKey(keys []string, name string) []string {
	out := keys[:0]
	for _, k := range keys {
		if !strings.EqualFold(k, name) {
			out = append(out, k)
		}
	}
	return out
}

func placeColumn(cols []Column, c Column, first bool, after string) ([]Column, error) {
	if first {
		return append([]Column{c}, cols...), nil
	}
	if after != "" {
		for i := range cols {
			if strings.EqualFold(cols[i].Name, after) {
				out := append([]Column{}, cols[:i+1]...)
				out = append(out, c)
				return append(out, cols[i+1:]...), nil
			}
		}
		return nil, sqlErr(1054, "42S22", "Unknown column '%s' in 'table definition'", after)
	}
	return append(cols, c), nil
}

func (r *run) alterTable(n *AlterTable) (*Result, error) {
	t, err := r.table(n.Table)
	if err != nil {
		return nil, err
	}
	if t.virtual {
		return nil, sqlErr(1142, "42000", "ALTER command denied for table '%s'", n.Table)
	}
	t.inferred = false
	needRekey := false
	for _, a := range n.Actions {
		switch a.Kind {
		case "IGNORE":
		case "ADD":
			c := *a.Col
			if i, _ := t.col(c.Name); i >= 0 {
				if a.IfNot {
					continue
				}
				return nil, sqlErr(1060, "42S21", "Duplicate column name '%s'", c.Name)
			}
			if t.Columns, err = placeColumn(t.Columns, c, a.First, a.After); err != nil {
				return nil, err
			}
			if len(a.Keys) > 0 {
				t.PK = a.Keys
				needRekey = true
			}
			var def Value
			if c.Default != nil || c.NotNull {
				if def, err = r.defaultOf(&c); err != nil {
					return nil, err
				}
				if def, err = coerceWrite(def, &c); err != nil {
					return nil, err
				}
			}
			next := int64(0)
			if c.AutoInc {
				t.AutoInc = 0
			}
			if def != nil || c.AutoInc {
				if err := r.rewrite(t, func(_ string, doc map[string]any) error {
					if c.AutoInc {
						next++
						doc[c.Name] = toDoc(next, &c)
					} else if _, has := doc[c.Name]; !has {
						doc[c.Name] = toDoc(def, &c)
					}
					return nil
				}); err != nil {
					return nil, err
				}
			}
			if c.AutoInc {
				t.AutoInc = next + 1
			}
		case "DROP":
			i, c := t.col(a.Name)
			if i < 0 {
				if a.IfExis {
					continue
				}
				return nil, sqlErr(1091, "42000", "Can't DROP '%s'; check that column/key exists", a.Name)
			}
			name := c.Name
			t.Columns = append(t.Columns[:i], t.Columns[i+1:]...)
			if len(t.PK) > 0 && len(dropKey(append([]string{}, t.PK...), name)) != len(t.PK) {
				t.PK = dropKey(t.PK, name)
				needRekey = true
			}
			var us [][]string
			for _, u := range t.Uniques {
				if u = dropKey(u, name); len(u) > 0 {
					us = append(us, u)
				}
			}
			t.Uniques = us
			var ixs []IndexDef
			for _, ix := range t.Indexes {
				if ix.Cols = dropKey(ix.Cols, name); len(ix.Cols) > 0 {
					ixs = append(ixs, ix)
				}
			}
			t.Indexes = ixs
			if err := r.rewrite(t, func(_ string, doc map[string]any) error {
				delete(doc, name)
				return nil
			}); err != nil {
				return nil, err
			}
		case "MODIFY", "CHANGE", "RENAMECOL":
			i, oldc := t.col(a.Name)
			if i < 0 {
				return nil, sqlErr(1054, "42S22", "Unknown column '%s' in '%s'", a.Name, t.Name)
			}
			old := *oldc
			nc := old
			if a.Kind == "RENAMECOL" {
				nc.Name = a.Col.Name
			} else {
				nc = *a.Col
			}
			if !strings.EqualFold(nc.Name, old.Name) {
				if j, _ := t.col(nc.Name); j >= 0 {
					return nil, sqlErr(1060, "42S21", "Duplicate column name '%s'", nc.Name)
				}
			}
			for _, k := range t.PK {
				if strings.EqualFold(k, old.Name) {
					nc.NotNull = true
				}
			}
			t.Columns = append(t.Columns[:i], t.Columns[i+1:]...)
			if a.First || a.After != "" {
				if t.Columns, err = placeColumn(t.Columns, nc, a.First, a.After); err != nil {
					return nil, err
				}
			} else {
				t.Columns = append(t.Columns[:i], append([]Column{nc}, t.Columns[i:]...)...)
			}
			renameKeys(t.PK, old.Name, nc.Name)
			for _, u := range t.Uniques {
				renameKeys(u, old.Name, nc.Name)
			}
			for _, ix := range t.Indexes {
				renameKeys(ix.Cols, old.Name, nc.Name)
			}
			retype := a.Kind != "RENAMECOL" && (nc.Type != old.Type || nc.Scale != old.Scale || nc.Unsigned != old.Unsigned)
			if err := r.rewrite(t, func(_ string, doc map[string]any) error {
				v, has := doc[old.Name]
				if !has {
					return nil
				}
				delete(doc, old.Name)
				if retype {
					sv, err := coerceWrite(fromDoc(v, &old), &nc)
					if err != nil {
						return err
					}
					v = toDoc(sv, &nc)
				}
				if v != nil {
					doc[nc.Name] = v
				}
				return nil
			}); err != nil {
				return nil, err
			}
			if retype && len(t.PK) > 0 {
				needRekey = true
			}
		case "RENAME":
			to := baseName(a.Name)
			if r.tx.HasCollection(to) {
				return nil, sqlErr(1050, "42S01", "Table '%s' already exists", to)
			}
			if err := r.tx.CreateCollection(to); err != nil {
				return nil, sqlErr(1103, "42000", "Incorrect table name '%s'", to)
			}
			from := t.Name
			type item struct {
				id  string
				doc map[string]any
			}
			var all []item
			if err := r.tx.ScanDocs(from, func(id string, doc map[string]any) bool {
				all = append(all, item{id, doc})
				return true
			}); err != nil {
				return nil, err
			}
			for _, it := range all {
				delete(it.doc, "_id")
				if err := r.tx.Upsert(to, it.id, it.doc); err != nil {
					return nil, err
				}
			}
			if err := r.tx.DropCollectionTx(from); err != nil {
				return nil, err
			}
			r.forget(from)
			t.Name = to
		case "ADDPK":
			if len(t.PK) > 0 && !(len(t.PK) == 1 && t.PK[0] == "_id") {
				return nil, sqlErr(1068, "42000", "Multiple primary key defined")
			}
			t.PK = a.Keys
			if err := validateTable(t); err != nil {
				return nil, err
			}
			needRekey = true
		case "DROPPK":
			t.PK = nil
		case "ADDUNIQUE", "ADDINDEX":
			if a.Name != "" && t.keyNameTaken(a.Name) {
				return nil, sqlErr(1061, "42000", "Duplicate key name '%s'", a.Name)
			}
			if err := r.addKey(t, a.Name, a.Keys, a.Kind == "ADDUNIQUE"); err != nil {
				return nil, err
			}
			if err := validateTable(t); err != nil {
				return nil, err
			}
		case "DROPINDEX":
			if strings.EqualFold(a.Name, "PRIMARY") {
				t.PK = nil
				continue
			}
			t.dropKeyByName(a.Name)
		case "RENAMEINDEX":
			for i := range t.Indexes {
				if strings.EqualFold(t.Indexes[i].Name, a.Name) {
					if t.keyNameTaken(a.Col.Name) {
						return nil, sqlErr(1061, "42000", "Duplicate key name '%s'", a.Col.Name)
					}
					t.Indexes[i].Name = a.Col.Name
				}
			}
		case "AUTOINC":
			t.AutoInc = a.Value
		case "SETDEFAULT":
			_, c := t.col(a.Name)
			if c == nil {
				return nil, sqlErr(1054, "42S22", "Unknown column '%s' in '%s'", a.Name, t.Name)
			}
			c.Default = a.Col.Default
		}
	}
	if needRekey {
		if err := r.rekey(t); err != nil {
			return nil, err
		}
	}
	if err := saveTable(r.tx, t); err != nil {
		return nil, err
	}
	r.forget(t.Name)
	return ok(), nil
}
