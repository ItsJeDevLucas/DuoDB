package db

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Index is a secondary index on one or more document fields. Lookups on the
// indexed fields read only the matching documents instead of the whole
// collection.
//
// Index entries are stored as keys
//
//	idx\x00<collection>\x00<index>\x00<encoded values><document id>
//
// The values are encoded so that byte order is value order: NULL, false,
// true, numbers, text, binary, then objects and arrays. Text is folded to
// lower case without trailing spaces, so lookups are case-insensitive like
// MySQL; callers that need exact matches check the documents they get.
type Index struct {
	Name   string   `json:"name"`
	Fields []string `json:"fields"` // field paths, dotted for nested fields
	Unique bool     `json:"unique,omitempty"`
	Source string   `json:"source,omitempty"` // "sql" for indexes that belong to table keys
}

const indexMeta = "indexes"

// ErrUnique is returned (wrapped in a *UniqueError) when a write would give
// two documents the same values in a unique index.
var ErrUnique = errors.New("db: duplicate value in unique index")

// ErrIndexExists is returned when an index with the same name but other
// fields already exists.
var ErrIndexExists = errors.New("db: an index with that name already exists")

// UniqueError tells which index and value collided.
type UniqueError struct {
	Coll, Index, Value, ID string // ID is the document that already has the value
}

func (e *UniqueError) Error() string {
	return fmt.Sprintf("db: duplicate value %s for unique index %s on %s", e.Value, e.Index, e.Coll)
}

func (e *UniqueError) Unwrap() error { return ErrUnique }

func idxPrefix(coll, name string) string { return "idx\x00" + coll + "\x00" + name + "\x00" }
func idxCollPrefix(coll string) string   { return "idx\x00" + coll + "\x00" }

// value encoding

const (
	tagNull  byte = 0x01
	tagFalse byte = 0x02
	tagTrue  byte = 0x03
	tagNum   byte = 0x04
	tagText  byte = 0x05
	tagBin   byte = 0x06
	tagJSON  byte = 0x07
)

func appendEscaped(b []byte, s string) []byte {
	for i := 0; i < len(s); i++ {
		if s[i] == 0 {
			b = append(b, 0, 0xFF)
		} else {
			b = append(b, s[i])
		}
	}
	return append(b, 0, 1)
}

func appendNum(b []byte, f float64, i int64) []byte {
	if f == 0 {
		f = 0 // -0 and 0 are the same
	}
	bits := math.Float64bits(f)
	if f >= 0 {
		bits ^= 1 << 63
	} else {
		bits = ^bits
	}
	b = append(b, tagNum)
	for s := 56; s >= 0; s -= 8 {
		b = append(b, byte(bits>>s))
	}
	u := uint64(i) ^ 1<<63
	for s := 56; s >= 0; s -= 8 {
		b = append(b, byte(u>>s))
	}
	return b
}

// floatParts gives a float's int64 tie-breaker: itself when whole, else its
// floor
func floatParts(f float64) (float64, int64) {
	switch {
	case f >= math.MaxInt64:
		return f, math.MaxInt64
	case f <= math.MinInt64:
		return f, math.MinInt64
	}
	return f, int64(math.Floor(f))
}

type anyJSON struct{}

// AnyJSON as a lower Bound with no upper Bound selects every object and array.
var AnyJSON any = anyJSON{}

// FoldText is how text appears in an index: lower case, no trailing spaces.
func FoldText(s string) string { return strings.ToLower(strings.TrimRight(s, " ")) }

// AppendIndexValue appends the index encoding of v.
func AppendIndexValue(b []byte, v any) []byte {
	switch x := v.(type) {
	case nil:
		return append(b, tagNull)
	case anyJSON:
		return append(b, tagJSON)
	case bool:
		if x {
			return append(b, tagTrue)
		}
		return append(b, tagFalse)
	case json.Number:
		if i, err := strconv.ParseInt(string(x), 10, 64); err == nil {
			return appendNum(b, float64(i), i)
		}
		if u, err := strconv.ParseUint(string(x), 10, 64); err == nil {
			return appendNum(b, float64(u), math.MaxInt64)
		}
		f, err := x.Float64()
		if err != nil {
			return appendEscaped(append(b, tagText), FoldText(string(x)))
		}
		f, i := floatParts(f)
		return appendNum(b, f, i)
	case float64:
		f, i := floatParts(x)
		return appendNum(b, f, i)
	case float32:
		f, i := floatParts(float64(x))
		return appendNum(b, f, i)
	case int:
		return appendNum(b, float64(x), int64(x))
	case int64:
		return appendNum(b, float64(x), x)
	case int32:
		return appendNum(b, float64(x), int64(x))
	case uint64:
		if x > math.MaxInt64 {
			return appendNum(b, float64(x), math.MaxInt64)
		}
		return appendNum(b, float64(x), int64(x))
	case string:
		return appendEscaped(append(b, tagText), FoldText(x))
	case []byte:
		return appendEscaped(append(b, tagBin), string(x))
	}
	j, err := json.Marshal(v)
	if err != nil {
		j = []byte(fmt.Sprint(v))
	}
	return appendEscaped(append(b, tagJSON), string(j))
}

// skipValue returns b without its first encoded value
func skipValue(b []byte) ([]byte, bool) {
	if len(b) == 0 {
		return nil, false
	}
	switch b[0] {
	case tagNull, tagFalse, tagTrue:
		return b[1:], true
	case tagNum:
		if len(b) < 17 {
			return nil, false
		}
		return b[17:], true
	case tagText, tagBin, tagJSON:
		for i := 1; i+1 < len(b); i++ {
			if b[i] == 0 {
				if b[i+1] == 1 {
					return b[i+2:], true
				}
				i++ // 0x00 0xFF
			}
		}
	}
	return nil, false
}

// prefixEnd is the smallest key greater than every key that starts with p
func prefixEnd(p string) string {
	b := []byte(p)
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] < 0xFF {
			b[i]++
			return string(b[:i+1])
		}
	}
	return ""
}

// fieldValue reads a field for indexing: an exact top-level key first, then a
// dotted path
func fieldValue(doc Document, path string) any {
	if v, ok := doc[path]; ok {
		return v
	}
	if strings.Contains(path, ".") {
		if v, ok := getPath(doc, path); ok {
			return v
		}
	}
	return nil
}

func indexTuple(ix Index, doc Document) (string, bool) {
	var b []byte
	hasNull := false
	for _, f := range ix.Fields {
		v := fieldValue(doc, f)
		if v == nil {
			hasNull = true
		}
		b = AppendIndexValue(b, v)
	}
	return string(b), hasNull
}

// definitions

// Indexes lists the indexes of coll.
func (tx *Tx) Indexes(coll string) []Index {
	if tx.idx != nil {
		if ix, ok := tx.idx[coll]; ok {
			return ix
		}
	}
	var out []Index
	if raw := tx.CollectionMeta(coll, indexMeta); raw != nil {
		_ = json.Unmarshal(raw, &out)
	}
	if tx.idx == nil {
		tx.idx = map[string][]Index{}
	}
	tx.idx[coll] = out
	return out
}

func (tx *Tx) saveIndexes(coll string, ix []Index) error {
	delete(tx.idx, coll)
	if len(ix) == 0 {
		return tx.SetCollectionMeta(coll, indexMeta, nil)
	}
	b, err := json.Marshal(ix)
	if err != nil {
		return err
	}
	return tx.SetCollectionMeta(coll, indexMeta, b)
}

// CreateIndex adds an index to coll and fills it from the documents already
// there. Creating an index that exists with the same fields does nothing.
func (tx *Tx) CreateIndex(coll string, ix Index) error {
	if err := validName(coll); err != nil {
		return err
	}
	if err := validName(ix.Name); err != nil {
		return fmt.Errorf("db: index name: %w", err)
	}
	if len(ix.Fields) == 0 {
		return fmt.Errorf("db: index %s needs at least one field", ix.Name)
	}
	if ix.Source == "" && (strings.HasPrefix(ix.Name, "key:") || strings.HasPrefix(ix.Name, "unique:")) {
		return fmt.Errorf("db: index names starting with key: or unique: belong to SQL tables")
	}
	for _, f := range ix.Fields {
		if f == "" || f == "_id" {
			return fmt.Errorf("db: index %s: field %q can not be indexed", ix.Name, f)
		}
	}
	list := tx.Indexes(coll)
	for _, cur := range list {
		if strings.EqualFold(cur.Name, ix.Name) {
			if cur.Unique == ix.Unique && strings.Join(cur.Fields, "\x00") == strings.Join(ix.Fields, "\x00") {
				return nil
			}
			return fmt.Errorf("%w: %s", ErrIndexExists, ix.Name)
		}
	}
	tx.ensureCollection(coll)
	if err := tx.fillIndex(coll, ix); err != nil {
		return err
	}
	return tx.saveIndexes(coll, append(append([]Index(nil), list...), ix))
}

func (tx *Tx) fillIndex(coll string, ix Index) error {
	ttl := tx.ttlFor(coll)
	seen := map[string]string{}
	var ferr error
	err := tx.ScanDocs(coll, func(id string, doc Document) bool {
		t, hasNull := indexTuple(ix, doc)
		if ix.Unique && !hasNull {
			if other, dup := seen[t]; dup {
				ferr = &UniqueError{Coll: coll, Index: ix.Name, Value: describe(ix, doc), ID: other}
				return false
			}
			seen[t] = id
		}
		tx.st.Put(idxPrefix(coll, ix.Name)+t+id, nil, ttl)
		return true
	})
	if err != nil {
		return err
	}
	return ferr
}

// ErrSQLIndex is returned when the document API tries to drop the index of a table key.
var ErrSQLIndex = errors.New("db: this index belongs to a SQL table key; use DROP INDEX in SQL")

// DropIndex removes an index and its entries.
func (tx *Tx) DropIndex(coll, name string) error {
	list := tx.Indexes(coll)
	for i, cur := range list {
		if strings.EqualFold(cur.Name, name) {
			for _, k := range tx.st.ScanKeysTx(idxPrefix(coll, cur.Name)) {
				tx.st.Delete(k)
			}
			rest := append(append([]Index(nil), list[:i]...), list[i+1:]...)
			return tx.saveIndexes(coll, rest)
		}
	}
	return ErrNotFound
}

// RebuildIndexes refills every index of coll from its documents.
func (tx *Tx) RebuildIndexes(coll string) error {
	for _, k := range tx.st.ScanKeysTx(idxCollPrefix(coll)) {
		tx.st.Delete(k)
	}
	for _, ix := range tx.Indexes(coll) {
		if err := tx.fillIndex(coll, ix); err != nil {
			return err
		}
	}
	return nil
}

func (tx *Tx) dropIndexEntries(coll string) {
	for _, k := range tx.st.ScanKeysTx(idxCollPrefix(coll)) {
		tx.st.Delete(k)
	}
}

func describe(ix Index, doc Document) string {
	parts := make([]string, len(ix.Fields))
	for i, f := range ix.Fields {
		parts[i] = fmt.Sprint(fieldValue(doc, f))
	}
	return strings.Join(parts, "-")
}

// reindex updates the index entries of document id from old to doc (either may
// be nil). It checks unique indexes before changing anything
func (tx *Tx) reindex(coll, id string, old, doc Document) error {
	list := tx.Indexes(coll)
	if len(list) == 0 {
		return nil
	}
	type change struct {
		ix       Index
		from, to string
		del, put bool
	}
	changes := make([]change, 0, len(list))
	for _, ix := range list {
		var c change
		c.ix = ix
		if old != nil {
			c.from, _ = indexTuple(ix, old)
			c.del = true
		}
		if doc != nil {
			var hasNull bool
			c.to, hasNull = indexTuple(ix, doc)
			c.put = true
			if c.del && c.from == c.to {
				continue
			}
			if ix.Unique && !hasNull {
				p := idxPrefix(coll, ix.Name) + c.to
				for _, k := range tx.st.ScanKeysTx(p) {
					if other := k[len(p):]; other != id {
						return &UniqueError{Coll: coll, Index: ix.Name, Value: describe(ix, doc), ID: other}
					}
				}
			}
		}
		changes = append(changes, c)
	}
	ttl := tx.ttlFor(coll)
	for _, c := range changes {
		if c.del {
			tx.st.Delete(idxPrefix(coll, c.ix.Name) + c.from + id)
		}
		if c.put {
			tx.st.Put(idxPrefix(coll, c.ix.Name)+c.to+id, nil, ttl)
		}
	}
	return nil
}

// lookups

// Bound is one end of an index range.
type Bound struct {
	Value     any
	Inclusive bool
}

// IndexScan returns the ids of documents whose first len(eq) indexed fields
// equal eq and, when lo or hi is given, whose next field lies in that range.
// Ids come in index order. Text compares case-insensitively, so callers that
// need exact matches must check the documents.
func (tx *Tx) IndexScan(coll, name string, eq []any, lo, hi *Bound) ([]string, error) {
	var ix *Index
	for _, cur := range tx.Indexes(coll) {
		if strings.EqualFold(cur.Name, name) {
			c := cur
			ix = &c
			break
		}
	}
	if ix == nil {
		return nil, ErrNotFound
	}
	n := len(eq)
	if lo != nil || hi != nil {
		n++
	}
	if n > len(ix.Fields) || n == 0 {
		return nil, fmt.Errorf("db: index %s has %d fields", ix.Name, len(ix.Fields))
	}
	base := idxPrefix(coll, ix.Name)
	var pb []byte
	for _, v := range eq {
		pb = AppendIndexValue(pb, v)
	}
	prefix := base + string(pb)
	from, to := prefix, ""
	if lo != nil || hi != nil {
		// a range stays within one type: numbers with numbers, text with text
		var tag byte
		if lo != nil {
			tag = AppendIndexValue(nil, lo.Value)[0]
		} else {
			tag = AppendIndexValue(nil, hi.Value)[0]
		}
		from = prefix + string([]byte{tag})
		to = prefix + string([]byte{tag + 1})
		if lo != nil {
			k := prefix + string(AppendIndexValue(nil, lo.Value))
			if lo.Inclusive {
				from = k
			} else {
				from = prefixEnd(k)
			}
		}
		if hi != nil {
			k := prefix + string(AppendIndexValue(nil, hi.Value))
			if hi.Inclusive {
				to = prefixEnd(k)
			} else {
				to = k
			}
		}
		if from >= to {
			return nil, nil
		}
	}
	keys := tx.st.ScanRangeTx(prefix, from, to)
	ids := make([]string, 0, len(keys))
	for _, k := range keys {
		rest := []byte(k[len(base):])
		ok := true
		for i := 0; i < len(ix.Fields) && ok; i++ {
			rest, ok = skipValue(rest)
		}
		if ok {
			ids = append(ids, string(rest))
		}
	}
	return ids, tx.st.Err()
}

// FindIndex returns the index of coll whose fields start with fields, preferring
// unique and shorter indexes.
func FindIndex(list []Index, fields ...string) (Index, bool) {
	best, found := Index{}, false
	for _, ix := range list {
		if len(ix.Fields) < len(fields) {
			continue
		}
		match := true
		for i, f := range fields {
			if ix.Fields[i] != f {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		if !found || (ix.Unique && !best.Unique) || (ix.Unique == best.Unique && len(ix.Fields) < len(best.Fields)) {
			best, found = ix, true
		}
	}
	return best, found
}

func sortedIndexes(list []Index) []Index {
	out := append([]Index(nil), list...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Indexes lists the indexes of coll.
func (d *DB) Indexes(coll string) ([]Index, error) {
	var out []Index
	err := d.View(func(tx *Tx) error {
		if !tx.HasCollection(coll) {
			return ErrNotFound
		}
		out = sortedIndexes(tx.Indexes(coll))
		return nil
	})
	return out, err
}

// CreateIndex adds an index to coll; see Tx.CreateIndex.
func (d *DB) CreateIndex(coll string, ix Index) error {
	return d.Update(func(tx *Tx) error { return tx.CreateIndex(coll, ix) })
}

// DropIndex removes an index that was made through the document API. Indexes
// of SQL table keys are dropped with SQL.
func (d *DB) DropIndex(coll, name string) error {
	return d.Update(func(tx *Tx) error {
		for _, ix := range tx.Indexes(coll) {
			if strings.EqualFold(ix.Name, name) && ix.Source != "" {
				return ErrSQLIndex
			}
		}
		return tx.DropIndex(coll, name)
	})
}

// ensureConfigIndexes creates the indexes listed under [collections.<name>]
// indexes in the config
func (d *DB) ensureConfigIndexes() error {
	if len(d.cfg.Collections) == 0 {
		return nil
	}
	return d.Update(func(tx *Tx) error {
		for coll, cc := range d.cfg.Collections {
			for _, f := range cc.Indexes {
				if err := tx.CreateIndex(coll, Index{Name: f, Fields: []string{f}}); err != nil && !errors.Is(err, ErrIndexExists) {
					return fmt.Errorf("index %s on %s: %w", f, coll, err)
				}
			}
		}
		return nil
	})
}
