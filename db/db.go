// Package db is DuoDB's embedded API. It layers key-value buckets and
// JSON document collections over one storage engine, so both share the same
// transactions and the same file.
//
// Key layout inside the engine (\x00 separates parts):
//
//	kv\x00<bucket>\x00<key>           key-value entries
//	doc\x00<collection>\x00<id>       JSON documents
//	meta\x00coll\x00<collection>      collection catalog
//	idx\x00<collection>\x00<index>\x00… secondary index entries (see Index)
package db

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ItsJeDevLucas/duodb/config"
	"github.com/ItsJeDevLucas/duodb/storage"
)

// DB is an open DuoDB database.
type DB struct {
	eng *storage.Engine
	cfg config.Config
}

// ErrInvalidName is returned for empty names or names containing a NUL byte.
var ErrInvalidName = errors.New("db: names must be non-empty and must not contain NUL bytes")

// Open opens a database with the given configuration.
func Open(cfg config.Config) (*DB, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	opts := storage.Options{
		Dir:               cfg.Storage.Dir,
		InMemory:          cfg.Storage.InMemory,
		SyncInterval:      time.Duration(cfg.Storage.SyncIntervalMs) * time.Millisecond,
		CompactAfterBytes: cfg.Storage.CompactAfterBytes,
		CacheBytes:        int64(cfg.Storage.CacheMB) << 20,
	}
	switch cfg.Storage.Sync {
	case config.SyncBatch:
		opts.Sync = storage.SyncBatch
	case config.SyncOff:
		opts.Sync = storage.SyncOff
	default:
		opts.Sync = storage.SyncAlways
	}
	eng, err := storage.Open(opts)
	if err != nil {
		return nil, err
	}
	d := &DB{eng: eng, cfg: cfg}
	if err := d.ensureConfigIndexes(); err != nil {
		eng.Close()
		return nil, err
	}
	return d, nil
}

// OpenMemory opens a throwaway in-memory database, handy for tests.
func OpenMemory() (*DB, error) {
	cfg := config.Default()
	cfg.Storage.InMemory = true
	return Open(cfg)
}

// Close closes the database.
func (d *DB) Close() error { return d.eng.Close() }

// Compact moves the log into data.db, removes expired keys and trims the file.
func (d *DB) Compact() error { return d.eng.Compact() }

// Update runs fn in one atomic transaction spanning KV and documents.
func (d *DB) Update(fn func(tx *Tx) error) error {
	return d.eng.Update(func(st *storage.Txn) error {
		return fn(&Tx{db: d, st: st})
	})
}

// Tx is a read-write transaction.
type Tx struct {
	db  *DB
	st  *storage.Txn
	idx map[string][]Index // index definitions read in this transaction
}

func validName(s string) error {
	if s == "" || strings.IndexByte(s, 0) >= 0 {
		return ErrInvalidName
	}
	return nil
}

func kvKey(bucket, key string) string { return "kv\x00" + bucket + "\x00" + key }

// key-value API

// Put stores value under bucket/key. A ttl of 0 means it never expires.
func (tx *Tx) Put(bucket, key string, value []byte, ttl time.Duration) error {
	if err := validName(bucket); err != nil {
		return err
	}
	tx.st.Put(kvKey(bucket, key), value, ttl)
	return nil
}

// Get reads bucket/key inside the transaction.
func (tx *Tx) Get(bucket, key string) ([]byte, bool) {
	return tx.st.Get(kvKey(bucket, key))
}

// Delete removes bucket/key.
func (tx *Tx) Delete(bucket, key string) { tx.st.Delete(kvKey(bucket, key)) }

// Put is a single-operation shortcut for Tx.Put.
func (d *DB) Put(bucket, key string, value []byte, ttl time.Duration) error {
	return d.Update(func(tx *Tx) error { return tx.Put(bucket, key, value, ttl) })
}

// Get reads bucket/key.
func (d *DB) Get(bucket, key string) ([]byte, bool, error) {
	if err := validName(bucket); err != nil {
		return nil, false, err
	}
	return d.eng.Get(kvKey(bucket, key))
}

// Delete removes bucket/key.
func (d *DB) Delete(bucket, key string) error {
	return d.Update(func(tx *Tx) error { tx.Delete(bucket, key); return nil })
}

// Scan calls fn for each key in bucket that starts with prefix, in order.
func (d *DB) Scan(bucket, prefix string, fn func(key string, value []byte) bool) error {
	if err := validName(bucket); err != nil {
		return err
	}
	base := kvKey(bucket, "")
	return d.eng.Scan(base+prefix, func(k string, v []byte) bool {
		return fn(k[len(base):], v)
	})
}

// Buckets lists key-value buckets that hold at least one live key.
func (d *DB) Buckets() ([]string, error) {
	var out []string
	err := d.eng.Scan("kv\x00", func(k string, _ []byte) bool {
		rest := k[len("kv\x00"):]
		if i := strings.IndexByte(rest, 0); i >= 0 {
			b := rest[:i]
			if len(out) == 0 || out[len(out)-1] != b {
				out = append(out, b)
			}
		}
		return true
	})
	return out, err
}

// Stats is a summary of the database for dashboards.
type Stats struct {
	Collections []CollectionStats `json:"collections"`
	Buckets     []BucketStats     `json:"buckets"`
	Documents   int               `json:"documents"`
	KVKeys      int               `json:"kv_keys"`
	LogBytes    int64             `json:"log_bytes"`
	DataBytes   int64             `json:"data_bytes"`
	InMemory    bool              `json:"in_memory"`
}

// CollectionStats is one collection's size.
type CollectionStats struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// BucketStats is one bucket's size.
type BucketStats struct {
	Name string `json:"name"`
	Keys int    `json:"keys"`
}

// Stats counts collections, documents, buckets and keys.
func (d *DB) Stats() (Stats, error) {
	st := Stats{Collections: []CollectionStats{}, Buckets: []BucketStats{}, InMemory: d.cfg.Storage.InMemory}
	colls, err := d.Collections()
	if err != nil {
		return st, err
	}
	for _, c := range colls {
		n, err := d.Count(c)
		if err != nil {
			return st, err
		}
		st.Collections = append(st.Collections, CollectionStats{c, n})
		st.Documents += n
	}
	err = d.eng.Scan("kv\x00", func(k string, _ []byte) bool {
		rest := k[len("kv\x00"):]
		if i := strings.IndexByte(rest, 0); i >= 0 {
			b := rest[:i]
			if n := len(st.Buckets); n == 0 || st.Buckets[n-1].Name != b {
				st.Buckets = append(st.Buckets, BucketStats{Name: b})
			}
			st.Buckets[len(st.Buckets)-1].Keys++
			st.KVKeys++
		}
		return true
	})
	es := d.eng.Stats()
	st.LogBytes, st.DataBytes = es.LogBytes, es.DataBytes
	return st, err
}

func wrap(op string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("db: %s: %w", op, err)
}
