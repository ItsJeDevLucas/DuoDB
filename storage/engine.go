// Package storage is DuoDB's ordered key-value core.
//
// Every higher-level structure (KV buckets, document collections, SQL tables)
// is stored as a key range in one Engine. Durability comes from an
// append-only write-ahead log (WAL) that is replayed on open and periodically
// compacted into a snapshot.
//
// This first engine keeps the full key space in an in-memory B-tree. It will
// be replaced by a paged on-disk B+tree behind the same API.
package storage

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/btree"
)

// SyncMode controls when the WAL is fsynced.
type SyncMode int

const (
	SyncAlways SyncMode = iota
	SyncBatch
	SyncOff
)

// Options configures an Engine.
type Options struct {
	Dir               string        // directory holding wal.log; ignored when InMemory
	InMemory          bool          // no files at all
	Sync              SyncMode      // see SyncMode
	SyncInterval      time.Duration // used with SyncBatch
	CompactAfterBytes int64         // compact the WAL once it grows past this size; 0 disables
	Now               func() time.Time
}

// ErrClosed is returned by operations on a closed Engine.
var ErrClosed = errors.New("storage: engine is closed")

type item struct {
	key     string
	val     []byte
	expires int64 // unix nanoseconds; 0 means never
}

func lessItem(a, b item) bool { return a.key < b.key }

// Engine is an ordered key-value store with single-writer transactions.
type Engine struct {
	opts Options

	writeMu sync.Mutex   // serialises writers (one transaction at a time)
	mu      sync.RWMutex // guards tree, closed
	tree    *btree.BTreeG[item]
	closed  bool

	// WAL state, guarded by writeMu (and syncMu for the batch syncer).
	syncMu  sync.Mutex
	wal     *os.File
	lock    *os.File // held for the engine's lifetime; stops a second process
	walSize int64
	dirty   bool
	stop    chan struct{}
	done    chan struct{}
}

const walName = "wal.log"

// Open opens (or creates) an engine and replays its WAL.
func Open(opts Options) (*Engine, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	e := &Engine{opts: opts, tree: btree.NewG(32, lessItem)}
	if opts.InMemory {
		return e, nil
	}
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("storage: %w", err)
	}
	lock, err := lockDir(opts.Dir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(opts.Dir, walName)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		lock.Close()
		return nil, fmt.Errorf("storage: %w", err)
	}
	e.lock = lock
	good, err := e.replay(f)
	if err != nil {
		f.Close()
		lock.Close()
		return nil, err
	}
	// Drop a torn tail left by a crash mid-write.
	if err := f.Truncate(good); err != nil {
		f.Close()
		lock.Close()
		return nil, fmt.Errorf("storage: truncating WAL: %w", err)
	}
	if _, err := f.Seek(good, io.SeekStart); err != nil {
		f.Close()
		lock.Close()
		return nil, fmt.Errorf("storage: %w", err)
	}
	e.wal, e.walSize = f, good
	if opts.Sync == SyncBatch {
		e.stop, e.done = make(chan struct{}), make(chan struct{})
		go e.batchSyncer()
	}
	return e, nil
}

// Close flushes and closes the engine.
func (e *Engine) Close() error {
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	e.mu.Unlock()
	if e.stop != nil {
		close(e.stop)
		<-e.done
	}
	if e.wal == nil {
		return nil
	}
	e.syncMu.Lock()
	defer e.syncMu.Unlock()
	if e.lock != nil {
		defer e.lock.Close()
	}
	if err := e.wal.Sync(); err != nil {
		e.wal.Close()
		return err
	}
	return e.wal.Close()
}

func (e *Engine) batchSyncer() {
	defer close(e.done)
	t := time.NewTicker(e.opts.SyncInterval)
	defer t.Stop()
	for {
		select {
		case <-e.stop:
			return
		case <-t.C:
			e.syncMu.Lock()
			if e.dirty {
				_ = e.wal.Sync()
				e.dirty = false
			}
			e.syncMu.Unlock()
		}
	}
}

func (e *Engine) live(it item) bool {
	return it.expires == 0 || it.expires > e.opts.Now().UnixNano()
}

// Get returns the value stored at key.
func (e *Engine) Get(key string) ([]byte, bool, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.closed {
		return nil, false, ErrClosed
	}
	it, ok := e.tree.Get(item{key: key})
	if !ok || !e.live(it) {
		return nil, false, nil
	}
	return bytes.Clone(it.val), true, nil
}

// GetEntry is Get that also returns the expiry time (zero if none).
func (e *Engine) GetEntry(key string) ([]byte, time.Time, bool, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.closed {
		return nil, time.Time{}, false, ErrClosed
	}
	it, ok := e.tree.Get(item{key: key})
	if !ok || !e.live(it) {
		return nil, time.Time{}, false, nil
	}
	var exp time.Time
	if it.expires != 0 {
		exp = time.Unix(0, it.expires)
	}
	return bytes.Clone(it.val), exp, true, nil
}

// ScanEntries is Scan that also passes each key's expiry time (zero if none).
func (e *Engine) ScanEntries(prefix string, fn func(key string, val []byte, expires time.Time) bool) error {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.closed {
		return ErrClosed
	}
	e.tree.AscendGreaterOrEqual(item{key: prefix}, func(it item) bool {
		if len(it.key) < len(prefix) || it.key[:len(prefix)] != prefix {
			return false
		}
		if !e.live(it) {
			return true
		}
		var exp time.Time
		if it.expires != 0 {
			exp = time.Unix(0, it.expires)
		}
		return fn(it.key, bytes.Clone(it.val), exp)
	})
	return nil
}

// Scan calls fn for every live key with the given prefix, in key order,
// until fn returns false. fn must not write to the engine.
func (e *Engine) Scan(prefix string, fn func(key string, val []byte) bool) error {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.closed {
		return ErrClosed
	}
	e.tree.AscendGreaterOrEqual(item{key: prefix}, func(it item) bool {
		if len(it.key) < len(prefix) || it.key[:len(prefix)] != prefix {
			return false
		}
		if !e.live(it) {
			return true
		}
		return fn(it.key, bytes.Clone(it.val))
	})
	return nil
}

// Stats describes the engine's current size.
type Stats struct {
	Keys     int   // keys in memory, including expired ones not yet cleaned up
	LogBytes int64 // size of the write-ahead log on disk
}

// Stats returns size information.
func (e *Engine) Stats() Stats {
	e.mu.RLock()
	n := e.tree.Len()
	e.mu.RUnlock()
	e.syncMu.Lock()
	sz := e.walSize
	e.syncMu.Unlock()
	return Stats{Keys: n, LogBytes: sz}
}

// Update runs fn in a write transaction. If fn returns nil, all of its writes
// are committed atomically; otherwise none are.
func (e *Engine) Update(fn func(tx *Txn) error) error {
	tx, err := e.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// Begin starts a write transaction that stays open until Commit or Rollback.
// It holds the engine's single write lock the whole time, so other writers
// wait: keep it short, and always end it.
func (e *Engine) Begin() (*Txn, error) {
	e.writeMu.Lock()
	e.mu.RLock()
	closed := e.closed
	e.mu.RUnlock()
	if closed {
		e.writeMu.Unlock()
		return nil, ErrClosed
	}
	return &Txn{e: e, pending: map[string]*op{}}, nil
}

// ErrTxDone is returned when a transaction is used after Commit or Rollback.
var ErrTxDone = errors.New("storage: transaction already ended")

// Commit writes the transaction's changes and releases the write lock.
func (t *Txn) Commit() error {
	if t.done {
		return ErrTxDone
	}
	t.done = true
	defer t.e.writeMu.Unlock()
	return t.e.commit(t)
}

// Rollback drops the transaction's changes and releases the write lock.
// Calling it after Commit does nothing.
func (t *Txn) Rollback() {
	if t.done {
		return
	}
	t.done = true
	t.e.writeMu.Unlock()
}

type opKind byte

const (
	opPut opKind = 1
	opDel opKind = 2
)

type op struct {
	kind    opKind
	key     string
	val     []byte
	expires int64
}

// Txn is a write transaction. It sees its own uncommitted writes.
type Txn struct {
	e       *Engine
	ops     []*op
	pending map[string]*op
	done    bool
}

// Get reads key, including this transaction's own writes.
func (t *Txn) Get(key string) ([]byte, bool) {
	if o, ok := t.pending[key]; ok {
		if o.kind == opDel || (o.expires != 0 && o.expires <= t.e.opts.Now().UnixNano()) {
			return nil, false
		}
		return bytes.Clone(o.val), true
	}
	// Safe without e.mu: only writers mutate the tree, and we hold writeMu.
	it, ok := t.e.tree.Get(item{key: key})
	if !ok || !t.e.live(it) {
		return nil, false
	}
	return bytes.Clone(it.val), true
}

// ScanKeys returns the committed live keys with the given prefix. It does not
// include writes made earlier in this transaction.
func (t *Txn) ScanKeys(prefix string) []string {
	var keys []string
	// Safe without e.mu: only writers mutate the tree, and we hold writeMu.
	t.e.tree.AscendGreaterOrEqual(item{key: prefix}, func(it item) bool {
		if len(it.key) < len(prefix) || it.key[:len(prefix)] != prefix {
			return false
		}
		if t.e.live(it) {
			keys = append(keys, it.key)
		}
		return true
	})
	return keys
}

// ScanKeysTx returns the live keys with the given prefix as this transaction
// sees them: committed keys plus its own puts, minus its own deletes, sorted.
func (t *Txn) ScanKeysTx(prefix string) []string {
	keys := t.ScanKeys(prefix)
	if len(t.pending) == 0 {
		return keys
	}
	now := t.e.opts.Now().UnixNano()
	seen := make(map[string]bool, len(keys))
	out := keys[:0]
	for _, k := range keys {
		seen[k] = true
		if o, ok := t.pending[k]; ok && (o.kind == opDel || (o.expires != 0 && o.expires <= now)) {
			continue
		}
		out = append(out, k)
	}
	added := false
	for k, o := range t.pending {
		if seen[k] || !strings.HasPrefix(k, prefix) || o.kind == opDel || (o.expires != 0 && o.expires <= now) {
			continue
		}
		out = append(out, k)
		added = true
	}
	if added {
		sort.Strings(out)
	}
	return out
}

// Put stores val at key. A ttl of 0 means the key never expires.
func (t *Txn) Put(key string, val []byte, ttl time.Duration) {
	var exp int64
	if ttl > 0 {
		exp = t.e.opts.Now().Add(ttl).UnixNano()
	}
	o := &op{kind: opPut, key: key, val: bytes.Clone(val), expires: exp}
	t.ops = append(t.ops, o)
	t.pending[key] = o
}

// PutUntil stores val at key, expiring at exp (zero means never).
func (t *Txn) PutUntil(key string, val []byte, exp time.Time) {
	var n int64
	if !exp.IsZero() {
		n = exp.UnixNano()
	}
	o := &op{kind: opPut, key: key, val: bytes.Clone(val), expires: n}
	t.ops = append(t.ops, o)
	t.pending[key] = o
}

// Delete removes key.
func (t *Txn) Delete(key string) {
	o := &op{kind: opDel, key: key}
	t.ops = append(t.ops, o)
	t.pending[key] = o
}

func (e *Engine) commit(tx *Txn) error {
	if len(tx.ops) == 0 {
		return nil
	}
	if e.wal != nil {
		if err := e.writeFrame(encodeOps(tx.ops)); err != nil {
			return err
		}
	}
	e.mu.Lock()
	for _, o := range tx.ops {
		applyOp(e.tree, o)
	}
	e.mu.Unlock()
	if e.wal != nil && e.opts.CompactAfterBytes > 0 && e.walSize > e.opts.CompactAfterBytes {
		return e.compactLocked()
	}
	return nil
}

func applyOp(tree *btree.BTreeG[item], o *op) {
	if o.kind == opDel {
		tree.Delete(item{key: o.key})
		return
	}
	tree.ReplaceOrInsert(item{key: o.key, val: o.val, expires: o.expires})
}

// Frame layout: [payload length u32][crc32 of payload u32][payload].
// Payload: uvarint op count, then per op: kind byte, uvarint key length, key,
// and for puts: uvarint value length, value, varint expiry.
func encodeOps(ops []*op) []byte {
	var b []byte
	b = binary.AppendUvarint(b, uint64(len(ops)))
	for _, o := range ops {
		b = append(b, byte(o.kind))
		b = binary.AppendUvarint(b, uint64(len(o.key)))
		b = append(b, o.key...)
		if o.kind == opPut {
			b = binary.AppendUvarint(b, uint64(len(o.val)))
			b = append(b, o.val...)
			b = binary.AppendVarint(b, o.expires)
		}
	}
	return b
}

var errCorrupt = errors.New("corrupt frame")

func decodeOps(b []byte) ([]*op, error) {
	r := bytes.NewReader(b)
	n, err := binary.ReadUvarint(r)
	if err != nil {
		return nil, errCorrupt
	}
	readBytes := func() ([]byte, error) {
		l, err := binary.ReadUvarint(r)
		if err != nil || l > uint64(r.Len()) {
			return nil, errCorrupt
		}
		buf := make([]byte, l)
		_, err = io.ReadFull(r, buf)
		return buf, err
	}
	ops := make([]*op, 0, min(n, 1024))
	for i := uint64(0); i < n; i++ {
		k, err := r.ReadByte()
		if err != nil {
			return nil, errCorrupt
		}
		key, err := readBytes()
		if err != nil {
			return nil, errCorrupt
		}
		o := &op{kind: opKind(k), key: string(key)}
		switch o.kind {
		case opPut:
			if o.val, err = readBytes(); err != nil {
				return nil, errCorrupt
			}
			if o.expires, err = binary.ReadVarint(r); err != nil {
				return nil, errCorrupt
			}
		case opDel:
		default:
			return nil, errCorrupt
		}
		ops = append(ops, o)
	}
	return ops, nil
}

func (e *Engine) writeFrame(payload []byte) error {
	frame := make([]byte, 8, 8+len(payload))
	binary.LittleEndian.PutUint32(frame[0:4], uint32(len(payload)))
	binary.LittleEndian.PutUint32(frame[4:8], crc32.ChecksumIEEE(payload))
	frame = append(frame, payload...)
	e.syncMu.Lock()
	defer e.syncMu.Unlock()
	if _, err := e.wal.Write(frame); err != nil {
		return fmt.Errorf("storage: writing WAL: %w", err)
	}
	e.walSize += int64(len(frame))
	switch e.opts.Sync {
	case SyncAlways:
		if err := e.wal.Sync(); err != nil {
			return fmt.Errorf("storage: syncing WAL: %w", err)
		}
	case SyncBatch:
		e.dirty = true
	}
	return nil
}

// replay applies every intact frame and returns the offset after the last one.
func (e *Engine) replay(f *os.File) (int64, error) {
	r := bufio.NewReader(f)
	var off int64
	hdr := make([]byte, 8)
	for {
		if _, err := io.ReadFull(r, hdr); err != nil {
			return off, nil // EOF or torn header
		}
		n := binary.LittleEndian.Uint32(hdr[0:4])
		sum := binary.LittleEndian.Uint32(hdr[4:8])
		payload := make([]byte, n)
		if _, err := io.ReadFull(r, payload); err != nil {
			return off, nil // torn payload
		}
		if crc32.ChecksumIEEE(payload) != sum {
			return off, nil
		}
		ops, err := decodeOps(payload)
		if err != nil {
			return off, nil
		}
		for _, o := range ops {
			applyOp(e.tree, o)
		}
		off += 8 + int64(n)
	}
}

// Compact rewrites the WAL as a snapshot of the live data.
func (e *Engine) Compact() error {
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	if e.wal == nil {
		return nil
	}
	return e.compactLocked()
}

func (e *Engine) compactLocked() error {
	tmpPath := filepath.Join(e.opts.Dir, walName+".tmp")
	tmp, err := os.OpenFile(tmpPath, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("storage: compact: %w", err)
	}
	w := bufio.NewWriter(tmp)
	var size int64
	var batch []*op
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		p := encodeOps(batch)
		var hdr [8]byte
		binary.LittleEndian.PutUint32(hdr[0:4], uint32(len(p)))
		binary.LittleEndian.PutUint32(hdr[4:8], crc32.ChecksumIEEE(p))
		if _, err := w.Write(hdr[:]); err != nil {
			return err
		}
		if _, err := w.Write(p); err != nil {
			return err
		}
		size += 8 + int64(len(p))
		batch = batch[:0]
		return nil
	}
	var werr error
	e.tree.Ascend(func(it item) bool {
		if !e.live(it) {
			return true
		}
		batch = append(batch, &op{kind: opPut, key: it.key, val: it.val, expires: it.expires})
		if len(batch) >= 1000 {
			werr = flush()
		}
		return werr == nil
	})
	if werr == nil {
		werr = flush()
	}
	if werr == nil {
		werr = w.Flush()
	}
	if werr == nil {
		werr = tmp.Sync()
	}
	if werr != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return fmt.Errorf("storage: compact: %w", werr)
	}

	e.syncMu.Lock()
	defer e.syncMu.Unlock()
	if err := os.Rename(tmpPath, filepath.Join(e.opts.Dir, walName)); err != nil {
		tmp.Close()
		return fmt.Errorf("storage: compact: %w", err)
	}
	if d, err := os.Open(e.opts.Dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
	e.wal.Close()
	e.wal, e.walSize, e.dirty = tmp, size, false
	// Drop expired keys from memory too.
	e.mu.Lock()
	var expired []item
	e.tree.Ascend(func(it item) bool {
		if !e.live(it) {
			expired = append(expired, it)
		}
		return true
	})
	for _, it := range expired {
		e.tree.Delete(it)
	}
	e.mu.Unlock()
	return nil
}
