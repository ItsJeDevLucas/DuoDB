package db

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"
)

// Document is a JSON object. The "_id" field is its primary key.
type Document = map[string]any

// ErrNotFound is returned when a document does not exist.
var ErrNotFound = errors.New("db: not found")

// ErrDuplicateID is returned by Insert when the _id is already taken.
var ErrDuplicateID = errors.New("db: duplicate _id")

func docKey(coll, id string) string { return "doc\x00" + coll + "\x00" + id }
func docPrefix(coll string) string  { return "doc\x00" + coll + "\x00" }
func catalogKey(coll string) string { return "meta\x00coll\x00" + coll }

const catalogPrefix = "meta\x00coll\x00"

func newID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (tx *Tx) ttlFor(coll string) time.Duration {
	if cc, ok := tx.db.cfg.Collections[coll]; ok && cc.DefaultTTLSeconds > 0 {
		return time.Duration(cc.DefaultTTLSeconds) * time.Second
	}
	return 0
}

func (tx *Tx) ensureCollection(coll string) {
	if _, ok := tx.st.Get(catalogKey(coll)); !ok {
		tx.st.Put(catalogKey(coll), []byte(`{}`), 0)
	}
}

// Insert stores doc in coll and returns its _id. If doc has no _id, one is
// generated. Inserting an _id that already exists fails with ErrDuplicateID.
func (tx *Tx) Insert(coll string, doc Document) (string, error) {
	if err := validName(coll); err != nil {
		return "", err
	}
	id, err := idOf(doc)
	if err != nil {
		return "", err
	}
	if id == "" {
		id = newID()
	}
	if _, exists := tx.st.Get(docKey(coll, id)); exists {
		return "", fmt.Errorf("%w: %s", ErrDuplicateID, id)
	}
	out := cloneDoc(doc)
	out["_id"] = id
	b, err := json.Marshal(out)
	if err != nil {
		return "", wrap("insert", err)
	}
	if err := tx.reindex(coll, id, nil, out); err != nil {
		return "", err
	}
	tx.ensureCollection(coll)
	tx.st.Put(docKey(coll, id), b, tx.ttlFor(coll))
	return id, nil
}

// Upsert stores doc under id in coll, replacing any document with that id.
func (tx *Tx) Upsert(coll, id string, doc Document) error {
	if err := validName(coll); err != nil {
		return err
	}
	if id == "" {
		return fmt.Errorf("db: upsert needs an _id")
	}
	out := cloneDoc(doc)
	out["_id"] = id
	b, err := json.Marshal(out)
	if err != nil {
		return wrap("upsert", err)
	}
	if err := tx.reindex(coll, id, tx.indexedOld(coll, id), out); err != nil {
		return err
	}
	tx.ensureCollection(coll)
	tx.st.Put(docKey(coll, id), b, tx.ttlFor(coll))
	return nil
}

// indexedOld returns the stored document when coll has indexes that need it
func (tx *Tx) indexedOld(coll, id string) Document {
	if len(tx.Indexes(coll)) == 0 {
		return nil
	}
	d, err := tx.GetDoc(coll, id)
	if err != nil {
		return nil
	}
	return d
}

// GetDoc reads a document by _id inside the transaction.
func (tx *Tx) GetDoc(coll, id string) (Document, error) {
	b, ok := tx.st.Get(docKey(coll, id))
	if !ok {
		return nil, ErrNotFound
	}
	return decodeDoc(b)
}

// Replace overwrites the document with the given _id.
func (tx *Tx) Replace(coll, id string, doc Document) error {
	if _, ok := tx.st.Get(docKey(coll, id)); !ok {
		return ErrNotFound
	}
	out := cloneDoc(doc)
	out["_id"] = id
	b, err := json.Marshal(out)
	if err != nil {
		return wrap("replace", err)
	}
	if err := tx.reindex(coll, id, tx.indexedOld(coll, id), out); err != nil {
		return err
	}
	tx.st.Put(docKey(coll, id), b, tx.ttlFor(coll))
	return nil
}

// Patch merges fields into the document with the given _id. A field set to
// nil is removed. Dotted keys ("stats.level") set nested fields.
func (tx *Tx) Patch(coll, id string, fields Document) error {
	cur, err := tx.GetDoc(coll, id)
	if err != nil {
		return err
	}
	for k, v := range fields {
		if k == "_id" {
			continue
		}
		setPath(cur, k, v)
	}
	return tx.Replace(coll, id, cur)
}

// DeleteDoc removes the document with the given _id.
func (tx *Tx) DeleteDoc(coll, id string) error {
	if _, ok := tx.st.Get(docKey(coll, id)); !ok {
		return ErrNotFound
	}
	if err := tx.reindex(coll, id, tx.indexedOld(coll, id), nil); err != nil {
		return err
	}
	tx.st.Delete(docKey(coll, id))
	return nil
}

// Insert is a single-operation shortcut for Tx.Insert.
func (d *DB) Insert(coll string, doc Document) (id string, err error) {
	err = d.Update(func(tx *Tx) error {
		id, err = tx.Insert(coll, doc)
		return err
	})
	return id, err
}

// GetDoc reads a document by _id.
func (d *DB) GetDoc(coll, id string) (Document, error) {
	b, ok, err := d.eng.Get(docKey(coll, id))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNotFound
	}
	return decodeDoc(b)
}

// Patch is a single-operation shortcut for Tx.Patch.
func (d *DB) Patch(coll, id string, fields Document) error {
	return d.Update(func(tx *Tx) error { return tx.Patch(coll, id, fields) })
}

// DeleteDoc is a single-operation shortcut for Tx.DeleteDoc.
func (d *DB) DeleteDoc(coll, id string) error {
	return d.Update(func(tx *Tx) error { return tx.DeleteDoc(coll, id) })
}

// Collections lists the collections that have ever had a document.
func (d *DB) Collections() ([]string, error) {
	var out []string
	err := d.eng.Scan(catalogPrefix, func(k string, _ []byte) bool {
		out = append(out, k[len(catalogPrefix):])
		return true
	})
	return out, err
}

// FindOptions limits and orders Find results.
type FindOptions struct {
	Limit int    // 0 means no limit
	Skip  int    // results to skip, for paging
	Sort  string // field path; prefix with "-" for descending
}

// Count returns the number of documents in coll.
func (d *DB) Count(coll string) (int, error) {
	n := 0
	err := d.eng.Scan(docPrefix(coll), func(string, []byte) bool { n++; return true })
	return n, err
}

// DropCollection deletes coll and every document in it.
func (d *DB) DropCollection(coll string) error {
	if err := validName(coll); err != nil {
		return err
	}
	return d.Update(func(tx *Tx) error {
		if _, ok := tx.st.Get(catalogKey(coll)); !ok {
			return ErrNotFound
		}
		for _, k := range tx.st.ScanKeys(docPrefix(coll)) {
			tx.st.Delete(k)
		}
		tx.dropIndexEntries(coll)
		tx.st.Delete(catalogKey(coll))
		return nil
	})
}

// FindPage is Find that also returns how many documents matched in total,
// before Skip and Limit were applied.
func (d *DB) FindPage(coll string, filter Document, opts FindOptions) ([]Document, int, error) {
	all, err := d.Find(coll, filter, FindOptions{Sort: opts.Sort})
	if err != nil {
		return nil, 0, err
	}
	total := len(all)
	if opts.Skip > 0 {
		if opts.Skip >= len(all) {
			all = nil
		} else {
			all = all[opts.Skip:]
		}
	}
	if opts.Limit > 0 && len(all) > opts.Limit {
		all = all[:opts.Limit]
	}
	return all, total, nil
}

// Find returns documents in coll that match filter. See Match for the
// filter language. Without Sort, results are in _id order, or in index order
// when an index answered the filter. It reads a snapshot, so it does not wait
// for writers.
func (d *DB) Find(coll string, filter Document, opts FindOptions) ([]Document, error) {
	if err := validName(coll); err != nil {
		return nil, err
	}
	tx, err := d.BeginRead()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return tx.Find(coll, filter, opts)
}

// Find is DB.Find inside a transaction.
func (tx *Tx) Find(coll string, filter Document, opts FindOptions) ([]Document, error) {
	var out []Document
	enough := func() bool { return opts.Sort == "" && opts.Limit > 0 && len(out) >= opts.Skip+opts.Limit }
	if ids, ok, err := tx.planFind(coll, filter); err != nil {
		return nil, err
	} else if ok {
		for _, id := range ids {
			doc, err := tx.GetDoc(coll, id)
			if err != nil {
				continue // expired since it was indexed
			}
			m, err := Match(doc, filter)
			if err != nil {
				return nil, err
			}
			if m {
				out = append(out, doc)
				if enough() {
					break
				}
			}
		}
	} else {
		var ferr error
		err := tx.ScanDocs(coll, func(_ string, doc Document) bool {
			m, err := Match(doc, filter)
			if err != nil {
				ferr = err
				return false
			}
			if m {
				out = append(out, doc)
			}
			return !enough()
		})
		if err == nil {
			err = ferr
		}
		if err != nil {
			return nil, err
		}
	}
	if opts.Sort != "" {
		field, desc := strings.TrimPrefix(opts.Sort, "-"), strings.HasPrefix(opts.Sort, "-")
		sort.SliceStable(out, func(i, j int) bool {
			a, _ := getPath(out[i], field)
			b, _ := getPath(out[j], field)
			c := compare(a, b)
			if desc {
				return c > 0
			}
			return c < 0
		})
	}
	if opts.Skip > 0 {
		if opts.Skip >= len(out) {
			out = nil
		} else {
			out = out[opts.Skip:]
		}
	}
	if opts.Limit > 0 && len(out) > opts.Limit {
		out = out[:opts.Limit]
	}
	return out, nil
}

// planFind picks an index for filter and returns the candidate ids, or false
// when no index helps
func (tx *Tx) planFind(coll string, filter Document) ([]string, bool, error) {
	list := tx.Indexes(coll)
	if len(list) == 0 || len(filter) == 0 {
		return nil, false, nil
	}
	fields := make([]string, 0, len(filter))
	for f := range filter {
		fields = append(fields, f)
	}
	sort.Strings(fields)
	scalar := func(v any) bool {
		switch v.(type) {
		case map[string]any, []any:
			return false
		}
		return true
	}
	type plan struct {
		ix     Index
		eq     []any
		lo, hi *Bound
		rank   int
	}
	var best *plan
	for _, f := range fields {
		ix, ok := FindIndex(list, f)
		if !ok {
			continue
		}
		p := &plan{ix: ix}
		cond := filter[f]
		ops, isOps := cond.(map[string]any)
		if isOps && !hasOperators(ops) {
			isOps = false
		}
		switch {
		case !isOps:
			if !scalar(cond) {
				continue
			}
			p.eq, p.rank = []any{cond}, 3
		case ops["$eq"] != nil && scalar(ops["$eq"]):
			p.eq, p.rank = []any{ops["$eq"]}, 3
		case ops["$in"] != nil:
			arr, ok := ops["$in"].([]any)
			if !ok || len(arr) == 0 || len(arr) > 1000 {
				continue
			}
			for _, v := range arr {
				if !scalar(v) {
					arr = nil
					break
				}
			}
			if arr == nil {
				continue
			}
			p.eq, p.rank = arr, 2
		default:
			for op, v := range ops {
				if v == nil || !scalar(v) {
					continue
				}
				switch op {
				case "$gt":
					p.lo = &Bound{v, false}
				case "$gte":
					p.lo = &Bound{v, true}
				case "$lt":
					p.hi = &Bound{v, false}
				case "$lte":
					p.hi = &Bound{v, true}
				}
			}
			if p.lo == nil && p.hi == nil {
				continue
			}
			if p.lo != nil && p.hi != nil && AppendIndexValue(nil, p.lo.Value)[0] != AppendIndexValue(nil, p.hi.Value)[0] {
				continue
			}
			p.rank = 1
		}
		if best == nil || p.rank > best.rank || (p.rank == best.rank && p.ix.Unique && !best.ix.Unique) {
			best = p
		}
	}
	if best == nil {
		return nil, false, nil
	}
	if best.rank == 1 {
		ids, err := tx.IndexScan(coll, best.ix.Name, nil, best.lo, best.hi)
		return ids, err == nil, err
	}
	var ids []string
	seen := map[string]bool{}
	for _, v := range best.eq {
		got, err := tx.IndexScan(coll, best.ix.Name, []any{v}, nil, nil)
		if err != nil {
			return nil, false, err
		}
		for _, id := range got {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	return ids, true, nil
}

// Match reports whether doc satisfies filter.
//
// A filter maps field paths (dotted for nested fields) to either a literal
// value (equality) or an operator object: {"$eq","$ne","$gt","$gte","$lt",
// "$lte","$in","$exists"}. All conditions must hold.
func Match(doc Document, filter Document) (bool, error) {
	for path, cond := range filter {
		val, present := getPath(doc, path)
		ops, isOps := cond.(map[string]any)
		if !isOps || !hasOperators(ops) {
			if !present || compare(val, cond) != 0 {
				return false, nil
			}
			continue
		}
		for op, arg := range ops {
			ok, err := applyOperator(op, val, present, arg)
			if err != nil || !ok {
				return false, err
			}
		}
	}
	return true, nil
}

func hasOperators(m map[string]any) bool {
	for k := range m {
		if strings.HasPrefix(k, "$") {
			return true
		}
	}
	return false
}

func applyOperator(op string, val any, present bool, arg any) (bool, error) {
	switch op {
	case "$exists":
		want, _ := arg.(bool)
		return present == want, nil
	case "$eq":
		return present && compare(val, arg) == 0, nil
	case "$ne":
		return !present || compare(val, arg) != 0, nil
	case "$gt", "$gte", "$lt", "$lte":
		if !present || !comparable(val, arg) {
			return false, nil
		}
		c := compare(val, arg)
		switch op {
		case "$gt":
			return c > 0, nil
		case "$gte":
			return c >= 0, nil
		case "$lt":
			return c < 0, nil
		default:
			return c <= 0, nil
		}
	case "$in":
		list, ok := arg.([]any)
		if !ok {
			return false, fmt.Errorf("db: $in needs an array")
		}
		for _, x := range list {
			if present && compare(val, x) == 0 {
				return true, nil
			}
		}
		return false, nil
	}
	return false, fmt.Errorf("db: unknown operator %q", op)
}

// helpers

func idOf(doc Document) (string, error) {
	v, ok := doc["_id"]
	if !ok || v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("db: _id must be a string")
	}
	return s, nil
}

func decodeDoc(b []byte) (Document, error) {
	var d Document
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber() // keep large integers (e.g. Steam IDs) exact
	if err := dec.Decode(&d); err != nil {
		return nil, wrap("decode", err)
	}
	return d, nil
}

func cloneDoc(d Document) Document {
	out := make(Document, len(d)+1)
	for k, v := range d {
		out[k] = v
	}
	return out
}

func getPath(doc Document, path string) (any, bool) {
	var cur any = doc
	for _, p := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[p]; !ok {
			return nil, false
		}
	}
	return cur, true
}

func setPath(doc Document, path string, v any) {
	parts := strings.Split(path, ".")
	m := doc
	for _, p := range parts[:len(parts)-1] {
		next, ok := m[p].(map[string]any)
		if !ok {
			next = map[string]any{}
			m[p] = next
		}
		m = next
	}
	last := parts[len(parts)-1]
	if v == nil {
		delete(m, last)
	} else {
		m[last] = v
	}
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func toInt(v any) (int64, bool) {
	switch n := v.(type) {
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	case int:
		return int64(n), true
	case int64:
		return n, true
	case int32:
		return int64(n), true
	}
	return 0, false
}

func comparable(a, b any) bool {
	if _, ok := toFloat(a); ok {
		_, ok2 := toFloat(b)
		return ok2
	}
	_, as := a.(string)
	_, bs := b.(string)
	return as && bs
}

// compare orders values: nil < bool < number < string < other, with numbers
// compared numerically regardless of Go type
func compare(a, b any) int {
	rank := func(v any) int {
		switch v.(type) {
		case nil:
			return 0
		case bool:
			return 1
		case string:
			return 3
		}
		if _, ok := toFloat(v); ok {
			return 2
		}
		return 4
	}
	ra, rb := rank(a), rank(b)
	if ra != rb {
		return ra - rb
	}
	switch ra {
	case 0:
		return 0
	case 1:
		x, y := a.(bool), b.(bool)
		switch {
		case x == y:
			return 0
		case !x:
			return -1
		}
		return 1
	case 2:
		// compare whole numbers exactly, so large IDs such as Steam IDs (above
		// 2^53) don't collapse into the same float
		if xi, ok := toInt(a); ok {
			if yi, ok := toInt(b); ok {
				switch {
				case xi < yi:
					return -1
				case xi > yi:
					return 1
				}
				return 0
			}
		}
		x, _ := toFloat(a)
		y, _ := toFloat(b)
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	case 3:
		return strings.Compare(a.(string), b.(string))
	}
	if reflect.DeepEqual(a, b) {
		return 0
	}
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return strings.Compare(string(ja), string(jb))
}
