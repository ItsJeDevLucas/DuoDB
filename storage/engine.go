// Package storage is DuoDB's ordered key-value core.
//
// Every higher-level structure (KV buckets, document collections, SQL tables)
// is stored as a key range in one Engine.
//
// Data lives in data.db, a paged copy-on-write B+tree, so it does not have to
// fit in memory: only the pages in use are cached. A commit appends its
// changes to wal.log and to a memtable; once the log grows past a limit, a
// checkpoint merges the memtable into the tree and empties the log. Readers
// can take a snapshot that keeps seeing the data as it was, while writers go
// on (MVCC).
package storage

import (
	"bufio"
	"bytes"
	"container/list"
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
	Dir               string        // directory holding data.db and wal.log; ignored when InMemory
	InMemory          bool          // no files at all
	Sync              SyncMode      // see SyncMode
	SyncInterval      time.Duration // used with SyncBatch
	CompactAfterBytes int64         // checkpoint once the WAL passes this size; 0 means 64 MiB
	CacheBytes        int64         // page cache size; 0 means 64 MiB
	Now               func() time.Time
}

// ErrClosed is returned by operations on a closed Engine.
var ErrClosed = errors.New("storage: engine is closed")

// item is a memtable entry; del marks a key deleted since the last checkpoint
type item struct {
	key     string
	val     []byte
	expires int64 // unix nanoseconds; 0 means never
	del     bool
}

func lessItem(a, b item) bool { return a.key < b.key }

func newMem() *btree.BTreeG[item] { return btree.NewG(32, lessItem) }

// Engine is an ordered key-value store with single-writer transactions.
type Engine struct {
	opts Options

	writeMu sync.Mutex   // one writer at a time
	mu      sync.RWMutex // guards mem, root, count, closed and snaps
	mem     *btree.BTreeG[item]
	memSize int64
	pg      *pager // nil when InMemory
	root    pgid
	txid    uint64 // tree version of root
	count   int64
	closed  bool
	snaps   map[uint64]int // open snapshots per tree version

	syncMu  sync.Mutex
	wal     *os.File
	lock    *os.File
	walSize int64
	dirty   bool
	stop    chan struct{}
	done    chan struct{}
}

const walName = "wal.log"

// testHook lets tests copy the files at points where a crash could happen
var testHook func(point string)

// Open opens (or creates) an engine and replays its WAL.
func Open(opts Options) (*Engine, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.CompactAfterBytes <= 0 {
		opts.CompactAfterBytes = 64 << 20
	}
	if opts.CacheBytes <= 0 {
		opts.CacheBytes = 64 << 20
	}
	e := &Engine{opts: opts, mem: newMem(), snaps: map[uint64]int{}}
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
	fail := func(err error) (*Engine, error) {
		if e.pg != nil {
			e.pg.close()
		}
		if e.wal != nil {
			e.wal.Close()
		}
		lock.Close()
		return nil, err
	}
	e.lock = lock
	if e.pg, err = openPager(filepath.Join(opts.Dir, dataName), opts.CacheBytes); err != nil {
		return fail(err)
	}
	e.root, e.txid, e.count = e.pg.meta.root, e.pg.meta.txid, int64(e.pg.meta.keys)
	f, err := os.OpenFile(filepath.Join(opts.Dir, walName), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return fail(fmt.Errorf("storage: %w", err))
	}
	e.wal = f
	good, err := e.replay(f)
	if err != nil {
		return fail(err)
	}
	// drop a torn tail left by a crash mid-write
	if err := f.Truncate(good); err != nil {
		return fail(fmt.Errorf("storage: truncating WAL: %w", err))
	}
	if _, err := f.Seek(good, io.SeekStart); err != nil {
		return fail(fmt.Errorf("storage: %w", err))
	}
	e.walSize = good
	// a WAL from before data.db existed holds the whole database: move it into
	// the tree right away
	if e.walSize > e.opts.CompactAfterBytes || e.memSize > e.opts.CompactAfterBytes {
		if err := e.checkpoint(); err != nil {
			return fail(err)
		}
	}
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
	defer e.lock.Close()
	defer e.pg.close()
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

// view is one consistent version of the data: a memtable and a tree root
type view struct {
	e    *Engine
	mem  *btree.BTreeG[item]
	root pgid
}

func (e *Engine) current() view { return view{e, e.mem, e.root} }

// raw finds key, ignoring expiry
func (v view) raw(key string) (item, bool, error) {
	if it, ok := v.mem.Get(item{key: key}); ok {
		return it, !it.del, nil
	}
	if v.e.pg == nil {
		return item{}, false, nil
	}
	return v.e.pg.treeGet(v.root, key)
}

func (v view) get(key string) (item, bool, error) {
	it, ok, err := v.raw(key)
	if err != nil || !ok || !v.e.live(it) {
		return item{}, false, err
	}
	return it, true, nil
}

// scan calls fn for each live key with prefix from start on, in order, merging
// the memtable over the tree
func (v view) scan(prefix, start string, fn func(it item) bool) error {
	if start < prefix {
		start = prefix
	}
	var mem []item
	v.mem.AscendGreaterOrEqual(item{key: start}, func(it item) bool {
		if !strings.HasPrefix(it.key, prefix) {
			return false
		}
		mem = append(mem, it)
		return true
	})
	stopped := false
	emit := func(it item) bool {
		if it.del || !v.e.live(it) {
			return true
		}
		if !fn(it) {
			stopped = true
			return false
		}
		return true
	}
	if v.e.pg != nil {
		err := v.e.pg.treeWalk(v.root, start, prefix, func(it item) bool {
			for len(mem) > 0 && mem[0].key < it.key {
				if !emit(mem[0]) {
					return false
				}
				mem = mem[1:]
			}
			if len(mem) > 0 && mem[0].key == it.key {
				it = mem[0]
				mem = mem[1:]
			}
			return emit(it)
		})
		if err != nil || stopped {
			return err
		}
	}
	for _, it := range mem {
		if !emit(it) {
			break
		}
	}
	return nil
}

// Get returns the value stored at key.
func (e *Engine) Get(key string) ([]byte, bool, error) {
	v, _, ok, err := e.GetEntry(key)
	return v, ok, err
}

// GetEntry is Get that also returns the expiry time (zero if none).
func (e *Engine) GetEntry(key string) ([]byte, time.Time, bool, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.closed {
		return nil, time.Time{}, false, ErrClosed
	}
	it, ok, err := e.current().get(key)
	if err != nil || !ok {
		return nil, time.Time{}, false, err
	}
	return bytes.Clone(it.val), expTime(it.expires), true, nil
}

func expTime(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n)
}

// ScanEntries is Scan that also passes each key's expiry time (zero if none).
func (e *Engine) ScanEntries(prefix string, fn func(key string, val []byte, expires time.Time) bool) error {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.closed {
		return ErrClosed
	}
	return e.current().scan(prefix, prefix, func(it item) bool {
		return fn(it.key, bytes.Clone(it.val), expTime(it.expires))
	})
}

// Scan calls fn for every live key with the given prefix, in key order,
// until fn returns false. fn must not write to the engine.
func (e *Engine) Scan(prefix string, fn func(key string, val []byte) bool) error {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.closed {
		return ErrClosed
	}
	return e.current().scan(prefix, prefix, func(it item) bool {
		return fn(it.key, bytes.Clone(it.val))
	})
}

// Stats describes the engine's current size.
type Stats struct {
	Keys      int   // stored keys, including expired ones not yet cleaned up
	LogBytes  int64 // size of the write-ahead log on disk
	DataBytes int64 // size of data.db
	FreePages int64 // pages in data.db ready for reuse
}

// Stats returns size information.
func (e *Engine) Stats() Stats {
	e.mu.RLock()
	st := Stats{Keys: int(e.count)}
	e.mu.RUnlock()
	e.syncMu.Lock()
	st.LogBytes = e.walSize
	e.syncMu.Unlock()
	if e.pg != nil {
		e.writeMu.Lock()
		st.DataBytes = int64(e.pg.npages) * pageSize
		st.FreePages = int64(len(e.pg.free))
		for _, ids := range e.pg.pending {
			st.FreePages += int64(len(ids))
		}
		e.writeMu.Unlock()
	}
	return st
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

// BeginRead starts a read-only transaction on a snapshot. It takes no lock,
// so writers go on while it reads; it does not see their commits.
func (e *Engine) BeginRead() (*Txn, error) {
	s, err := e.Snapshot()
	if err != nil {
		return nil, err
	}
	return &Txn{e: e, snap: s}, nil
}

// ErrTxDone is returned when a transaction is used after Commit or Rollback.
var ErrTxDone = errors.New("storage: transaction already ended")

// ErrReadOnly is returned by Commit on a read-only transaction that tried to write.
var ErrReadOnly = errors.New("storage: write in a read-only transaction")

// Commit writes the transaction's changes and releases the write lock.
func (t *Txn) Commit() error {
	if t.done {
		return ErrTxDone
	}
	t.done = true
	if t.snap != nil {
		t.snap.Close()
		if t.ro {
			return ErrReadOnly
		}
		return t.err
	}
	defer t.e.writeMu.Unlock()
	if t.err != nil {
		return t.err
	}
	return t.e.commit(t)
}

// Rollback drops the transaction's changes and releases the write lock.
// Calling it after Commit does nothing.
func (t *Txn) Rollback() {
	if t.done {
		return
	}
	t.done = true
	if t.snap != nil {
		t.snap.Close()
		return
	}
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

// Txn is a transaction. A write transaction sees its own uncommitted writes;
// a read-only one (from BeginRead) sees its snapshot.
type Txn struct {
	e       *Engine
	ops     []*op
	pending map[string]*op
	done    bool
	snap    *Snapshot
	ro      bool  // a write was attempted on a read-only transaction
	err     error // first read error; Commit returns it
}

// ReadOnly reports whether the transaction came from BeginRead.
func (t *Txn) ReadOnly() bool { return t.snap != nil }

// Err returns the first error a read inside the transaction ran into.
func (t *Txn) Err() error { return t.err }

func (t *Txn) view() view {
	if t.snap != nil {
		return t.snap.v
	}
	// safe without e.mu: only the writer changes mem and root, and that is us
	return t.e.current()
}

func (t *Txn) fail(err error) {
	if err != nil && t.err == nil {
		t.err = err
	}
}

// Get reads key, including this transaction's own writes.
func (t *Txn) Get(key string) ([]byte, bool) {
	if o, ok := t.pending[key]; ok {
		if o.kind == opDel || (o.expires != 0 && o.expires <= t.e.opts.Now().UnixNano()) {
			return nil, false
		}
		return bytes.Clone(o.val), true
	}
	it, ok, err := t.view().get(key)
	t.fail(err)
	if !ok {
		return nil, false
	}
	return bytes.Clone(it.val), true
}

// ScanKeys returns the committed live keys with the given prefix. It does not
// include writes made earlier in this transaction.
func (t *Txn) ScanKeys(prefix string) []string {
	var keys []string
	t.fail(t.view().scan(prefix, prefix, func(it item) bool {
		keys = append(keys, it.key)
		return true
	}))
	return keys
}

// Scan calls fn for each live key with prefix and its value, as this
// transaction sees them, in key order, until fn returns false.
func (t *Txn) Scan(prefix string, fn func(key string, val []byte) bool) {
	if len(t.pending) == 0 {
		t.fail(t.view().scan(prefix, prefix, func(it item) bool {
			return fn(it.key, bytes.Clone(it.val))
		}))
		return
	}
	for _, k := range t.ScanKeysTx(prefix) {
		if v, ok := t.Get(k); ok && !fn(k, v) {
			return
		}
	}
}

// ScanKeysTx returns the live keys with the given prefix as this transaction
// sees them: committed keys plus its own puts, minus its own deletes, sorted.
func (t *Txn) ScanKeysTx(prefix string) []string {
	return t.ScanRangeTx(prefix, prefix, "")
}

// ScanRangeTx returns the keys with prefix that are >= from and, when to is
// not empty, < to, as this transaction sees them, sorted.
func (t *Txn) ScanRangeTx(prefix, from, to string) []string {
	if from < prefix {
		from = prefix
	}
	var keys []string
	t.fail(t.view().scan(prefix, from, func(it item) bool {
		if to != "" && it.key >= to {
			return false
		}
		keys = append(keys, it.key)
		return true
	}))
	if len(t.pending) == 0 {
		return keys
	}
	now := t.e.opts.Now().UnixNano()
	gone := func(o *op) bool { return o.kind == opDel || (o.expires != 0 && o.expires <= now) }
	seen := make(map[string]bool, len(keys))
	out := keys[:0]
	for _, k := range keys {
		seen[k] = true
		if o, ok := t.pending[k]; ok && gone(o) {
			continue
		}
		out = append(out, k)
	}
	added := false
	for k, o := range t.pending {
		if seen[k] || !strings.HasPrefix(k, prefix) || k < from || (to != "" && k >= to) || gone(o) {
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

func (t *Txn) add(o *op) {
	if t.snap != nil {
		t.ro = true
		return
	}
	t.ops = append(t.ops, o)
	t.pending[o.key] = o
}

// Put stores val at key. A ttl of 0 means the key never expires.
func (t *Txn) Put(key string, val []byte, ttl time.Duration) {
	var exp int64
	if ttl > 0 {
		exp = t.e.opts.Now().Add(ttl).UnixNano()
	}
	t.add(&op{kind: opPut, key: key, val: bytes.Clone(val), expires: exp})
}

// PutUntil stores val at key, expiring at exp (zero means never).
func (t *Txn) PutUntil(key string, val []byte, exp time.Time) {
	var n int64
	if !exp.IsZero() {
		n = exp.UnixNano()
	}
	t.add(&op{kind: opPut, key: key, val: bytes.Clone(val), expires: n})
}

// Delete removes key.
func (t *Txn) Delete(key string) {
	t.add(&op{kind: opDel, key: key})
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
	var err error
	for _, o := range tx.ops {
		if err = e.applyOp(o); err != nil {
			break
		}
	}
	e.mu.Unlock()
	if err != nil {
		return err
	}
	if e.pg != nil && (e.walSize > e.opts.CompactAfterBytes || e.memSize > e.opts.CompactAfterBytes) {
		return e.checkpoint()
	}
	return nil
}

// applyOp puts o in the memtable and keeps the key count up to date
func (e *Engine) applyOp(o *op) error {
	_, existed, err := e.current().raw(o.key)
	if err != nil {
		return err
	}
	it := item{key: o.key, val: o.val, expires: o.expires, del: o.kind == opDel}
	if prev, ok := e.mem.ReplaceOrInsert(it); ok {
		e.memSize -= int64(len(prev.key) + len(prev.val) + 48)
	}
	e.memSize += int64(len(it.key) + len(it.val) + 48)
	switch {
	case existed && it.del:
		e.count--
	case !existed && !it.del:
		e.count++
	}
	return nil
}

// replay applies every intact frame and returns the offset after the last one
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
			if err := e.applyOp(o); err != nil {
				return off, err
			}
		}
		off += 8 + int64(n)
	}
}

// Checkpoint merges the WAL into data.db now instead of waiting for the size limit.
func (e *Engine) Checkpoint() error {
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	if e.pg == nil {
		return nil
	}
	return e.checkpoint()
}

// checkpoint merges the memtable into data.db and empties the WAL. The caller
// holds writeMu
func (e *Engine) checkpoint() error {
	p := e.pg
	e.mu.RLock()
	oldest := ^uint64(0)
	for tx := range e.snaps {
		if tx < oldest {
			oldest = tx
		}
	}
	ops := make([]item, 0, e.mem.Len())
	e.mem.Ascend(func(it item) bool { ops = append(ops, it); return true })
	count := e.count
	e.mu.RUnlock()
	p.release(oldest)

	txid := p.meta.txid + 1
	w := &writer{p: p, now: e.opts.Now().UnixNano()}
	root, err := w.applyRoot(e.root, ops)
	if err != nil {
		return e.checkpointFailed(err)
	}
	if p.meta.freelist != 0 {
		if b, err := p.readRaw(p.meta.freelist); err == nil {
			for i := 0; i < len(b)/pageSize; i++ {
				w.freed = append(w.freed, p.meta.freelist+pgid(i))
			}
		}
	}
	p.pending[txid] = append(p.pending[txid], w.freed...)
	fl, err := p.writeFreelist()
	if err != nil {
		return e.checkpointFailed(err)
	}
	count -= int64(w.dropped)
	m := meta{root: root, freelist: fl, npages: p.npages, txid: txid, keys: uint64(count)}
	if testHook != nil {
		testHook("before-meta")
	}
	if err := p.commitMeta(m); err != nil {
		return e.checkpointFailed(err)
	}
	if testHook != nil {
		testHook("after-meta")
	}
	e.mu.Lock()
	e.root, e.txid, e.mem, e.memSize, e.count = root, txid, newMem(), 0, count
	e.mu.Unlock()

	e.syncMu.Lock()
	defer e.syncMu.Unlock()
	if err := e.wal.Truncate(0); err != nil {
		return fmt.Errorf("storage: truncating WAL: %w", err)
	}
	if _, err := e.wal.Seek(0, io.SeekStart); err != nil {
		return err
	}
	e.walSize, e.dirty = 0, false
	return e.wal.Sync()
}

// checkpointFailed puts the pager back as the last good meta describes it. Pages
// written so far are not referenced by anything and are free again
func (e *Engine) checkpointFailed(err error) error {
	p := e.pg
	p.mu.Lock()
	p.cache, p.lru, p.cacheUse = map[pgid]*list.Element{}, list.New(), 0
	p.mu.Unlock()
	p.npages = p.meta.npages
	p.pending = map[uint64][]pgid{}
	p.free = nil
	if p.meta.freelist != 0 {
		_ = p.loadFreelist()
	}
	return fmt.Errorf("storage: checkpoint: %w", err)
}

// Compact checkpoints the WAL into data.db, removes expired keys and gives
// free space at the end of data.db back.
func (e *Engine) Compact() error {
	e.writeMu.Lock()
	defer e.writeMu.Unlock()
	now := e.opts.Now().UnixNano()
	var expired []item
	if e.pg != nil {
		err := e.pg.treeWalk(e.root, "", "", func(it item) bool {
			if it.expires != 0 && it.expires <= now {
				expired = append(expired, it)
			}
			return true
		})
		if err != nil {
			return err
		}
	}
	e.mu.Lock()
	for _, it := range expired {
		if m, ok := e.mem.Get(item{key: it.key}); ok && (m.del || m.expires == 0 || m.expires > now) {
			continue // changed since the last checkpoint
		}
		e.mem.ReplaceOrInsert(item{key: it.key, del: true})
		e.count--
	}
	var gone []item
	e.mem.Ascend(func(it item) bool {
		if !it.del && it.expires != 0 && it.expires <= now {
			gone = append(gone, it)
		}
		return true
	})
	for _, it := range gone {
		if e.pg == nil {
			e.mem.Delete(it)
		} else {
			e.mem.ReplaceOrInsert(item{key: it.key, del: true})
		}
		e.count--
	}
	if e.pg == nil {
		var dels []item
		e.mem.Ascend(func(it item) bool {
			if it.del {
				dels = append(dels, it)
			}
			return true
		})
		for _, it := range dels {
			e.mem.Delete(it)
		}
	}
	e.mu.Unlock()
	if e.pg == nil {
		return nil
	}
	if err := e.checkpoint(); err != nil {
		return err
	}
	return e.trimFile()
}

// trimFile cuts free pages off the end of data.db
func (e *Engine) trimFile() error {
	p := e.pg
	e.mu.RLock()
	open := len(e.snaps)
	e.mu.RUnlock()
	if open > 0 {
		return nil
	}
	p.release(^uint64(0))
	start := p.npages
	// the second round can also cut the pages of the freelist the first one replaced
	for round := 0; round < 2; round++ {
		end := p.npages
		for len(p.free) > 0 && uint64(p.free[len(p.free)-1]) == end-1 {
			p.free = p.free[:len(p.free)-1]
			end--
		}
		p.npages = end
		var oldFL []pgid
		if p.meta.freelist != 0 {
			if b, err := p.readRaw(p.meta.freelist); err == nil {
				for i := 0; i < len(b)/pageSize; i++ {
					oldFL = append(oldFL, p.meta.freelist+pgid(i))
				}
			}
		}
		fl, err := p.writeFreelist()
		if err != nil {
			return err
		}
		m := p.meta
		m.freelist, m.npages, m.txid = fl, p.npages, m.txid+1
		if err := p.commitMeta(m); err != nil {
			return err
		}
		e.mu.Lock()
		e.txid = m.txid
		e.mu.Unlock()
		p.free = append(p.free, oldFL...)
		sort.Slice(p.free, func(i, j int) bool { return p.free[i] < p.free[j] })
	}
	if p.npages == start {
		return nil
	}
	return p.f.Truncate(int64(p.npages) * pageSize)
}
