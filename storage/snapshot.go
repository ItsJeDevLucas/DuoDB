package storage

import (
	"bytes"
	"time"
)

// Snapshot is a read-only view of the data at one moment. Commits made after
// it was taken are not visible through it. Close it when done: until then,
// pages it may read are not reused.
type Snapshot struct {
	v      view
	txid   uint64
	closed bool
}

// Snapshot takes a snapshot of the current data.
func (e *Engine) Snapshot() (*Snapshot, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, ErrClosed
	}
	txid := e.txid
	e.snaps[txid]++
	return &Snapshot{v: view{e: e, mem: e.mem.Clone(), root: e.root}, txid: txid}, nil
}

// Close releases the snapshot. It is safe to call more than once.
func (s *Snapshot) Close() {
	e := s.v.e
	e.mu.Lock()
	defer e.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	if e.snaps[s.txid]--; e.snaps[s.txid] <= 0 {
		delete(e.snaps, s.txid)
	}
}

// Get returns the value stored at key in the snapshot.
func (s *Snapshot) Get(key string) ([]byte, bool, error) {
	it, ok, err := s.v.get(key)
	if err != nil || !ok {
		return nil, false, err
	}
	return bytes.Clone(it.val), true, nil
}

// Scan calls fn for every live key with prefix in the snapshot, in key order,
// until fn returns false.
func (s *Snapshot) Scan(prefix string, fn func(key string, val []byte) bool) error {
	return s.v.scan(prefix, prefix, func(it item) bool { return fn(it.key, bytes.Clone(it.val)) })
}

// ScanEntries is Scan that also passes each key's expiry time.
func (s *Snapshot) ScanEntries(prefix string, fn func(key string, val []byte, expires time.Time) bool) error {
	return s.v.scan(prefix, prefix, func(it item) bool {
		return fn(it.key, bytes.Clone(it.val), expTime(it.expires))
	})
}
