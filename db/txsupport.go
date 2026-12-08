package db

import (
	"encoding/json"
	"strings"
)

// Begin starts a transaction that stays open until Commit or Rollback, for
// callers that cannot run their work inside one Update call, such as a SQL
// session between BEGIN and COMMIT. It holds the write lock while open.
func (d *DB) Begin() (*Tx, error) {
	st, err := d.eng.Begin()
	if err != nil {
		return nil, err
	}
	return &Tx{db: d, st: st}, nil
}

// Commit saves a transaction started with Begin.
func (tx *Tx) Commit() error { return tx.st.Commit() }

// Rollback drops a transaction started with Begin. It is safe after Commit.
func (tx *Tx) Rollback() { tx.st.Rollback() }

// ScanDocs calls fn for every document in coll as this transaction sees it,
// in _id order, until fn returns false.
func (tx *Tx) ScanDocs(coll string, fn func(id string, doc Document) bool) error {
	p := docPrefix(coll)
	for _, k := range tx.st.ScanKeysTx(p) {
		b, ok := tx.st.Get(k)
		if !ok {
			continue
		}
		doc, err := decodeDoc(b)
		if err != nil {
			return err
		}
		if !fn(k[len(p):], doc) {
			return nil
		}
	}
	return nil
}

// CountDocs counts the documents in coll as this transaction sees them.
func (tx *Tx) CountDocs(coll string) int { return len(tx.st.ScanKeysTx(docPrefix(coll))) }

// HasCollection reports whether coll exists.
func (tx *Tx) HasCollection(coll string) bool {
	_, ok := tx.st.Get(catalogKey(coll))
	return ok
}

// CollectionsTx lists collections as this transaction sees them.
func (tx *Tx) CollectionsTx() []string {
	var out []string
	for _, k := range tx.st.ScanKeysTx(catalogPrefix) {
		out = append(out, k[len(catalogPrefix):])
	}
	return out
}

// CreateCollection makes an empty collection. It does nothing if it exists.
func (tx *Tx) CreateCollection(coll string) error {
	if err := validName(coll); err != nil {
		return err
	}
	tx.ensureCollection(coll)
	return nil
}

// DropCollectionTx deletes coll, its documents and its metadata.
func (tx *Tx) DropCollectionTx(coll string) error {
	if !tx.HasCollection(coll) {
		return ErrNotFound
	}
	tx.TruncateCollection(coll)
	tx.st.Delete(catalogKey(coll))
	return nil
}

// TruncateCollection deletes every document in coll but keeps the collection
// and its metadata.
func (tx *Tx) TruncateCollection(coll string) {
	for _, k := range tx.st.ScanKeysTx(docPrefix(coll)) {
		tx.st.Delete(k)
	}
}

// CollectionMeta returns the named metadata entry of coll (for example the
// SQL table definition), or nil.
func (tx *Tx) CollectionMeta(coll, name string) json.RawMessage {
	b, ok := tx.st.Get(catalogKey(coll))
	if !ok {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m[name]
}

// SetCollectionMeta stores a metadata entry for coll, creating the collection
// if needed. A nil value removes the entry.
func (tx *Tx) SetCollectionMeta(coll, name string, v json.RawMessage) error {
	if err := validName(coll); err != nil {
		return err
	}
	m := map[string]json.RawMessage{}
	if b, ok := tx.st.Get(catalogKey(coll)); ok {
		_ = json.Unmarshal(b, &m)
		if m == nil {
			m = map[string]json.RawMessage{}
		}
	}
	if v == nil {
		delete(m, name)
	} else {
		m[name] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tx.st.Put(catalogKey(coll), b, 0)
	return nil
}

// catalogEntries returns every collection's raw catalog value, for backups.
func (d *DB) catalogEntries(fn func(coll string, meta []byte) bool) error {
	return d.eng.Scan(catalogPrefix, func(k string, v []byte) bool {
		return fn(strings.TrimPrefix(k, catalogPrefix), v)
	})
}
