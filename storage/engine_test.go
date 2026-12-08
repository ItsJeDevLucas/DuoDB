package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func open(t *testing.T, dir string, now func() time.Time) *Engine {
	t.Helper()
	e, err := Open(Options{Dir: dir, Sync: SyncAlways, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func put(t *testing.T, e *Engine, k, v string) {
	t.Helper()
	if err := e.Update(func(tx *Txn) error { tx.Put(k, []byte(v), 0); return nil }); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, e *Engine, k string) (string, bool) {
	t.Helper()
	v, ok, err := e.Get(k)
	if err != nil {
		t.Fatal(err)
	}
	return string(v), ok
}

func TestPersistAcrossReopen(t *testing.T) {
	dir := t.TempDir()
	e := open(t, dir, nil)
	put(t, e, "a", "1")
	put(t, e, "b", "2")
	e.Update(func(tx *Txn) error { tx.Delete("a"); return nil })
	e.Close()

	e = open(t, dir, nil)
	defer e.Close()
	if _, ok := get(t, e, "a"); ok {
		t.Fatal("deleted key came back")
	}
	if v, _ := get(t, e, "b"); v != "2" {
		t.Fatalf("b = %q", v)
	}
}

func TestFailedTxnWritesNothing(t *testing.T) {
	e := open(t, t.TempDir(), nil)
	defer e.Close()
	boom := errors.New("boom")
	err := e.Update(func(tx *Txn) error {
		tx.Put("x", []byte("1"), 0)
		if v, ok := tx.Get("x"); !ok || string(v) != "1" {
			t.Fatal("txn should see its own write")
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if _, ok := get(t, e, "x"); ok {
		t.Fatal("rolled-back write is visible")
	}
}

func TestTornTailIsDropped(t *testing.T) {
	dir := t.TempDir()
	e := open(t, dir, nil)
	put(t, e, "a", "1")
	put(t, e, "b", "2")
	e.Close()

	path := filepath.Join(dir, walName)
	info, _ := os.Stat(path)
	// Cut the last frame in half, as a crash mid-write would.
	if err := os.Truncate(path, info.Size()-3); err != nil {
		t.Fatal(err)
	}
	e = open(t, dir, nil)
	if v, _ := get(t, e, "a"); v != "1" {
		t.Fatal("intact frame lost")
	}
	if _, ok := get(t, e, "b"); ok {
		t.Fatal("torn frame applied")
	}
	put(t, e, "c", "3") // appends must land after the truncated tail
	e.Close()
	e = open(t, dir, nil)
	defer e.Close()
	if v, _ := get(t, e, "c"); v != "3" {
		t.Fatal("write after recovery lost")
	}
}

func TestTTLAndCompaction(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1000, 0)
	clock := func() time.Time { return now }
	e := open(t, dir, clock)
	e.Update(func(tx *Txn) error {
		tx.Put("short", []byte("x"), time.Minute)
		tx.Put("keep", []byte("y"), 0)
		return nil
	})
	if _, ok := get(t, e, "short"); !ok {
		t.Fatal("expired too early")
	}
	now = now.Add(2 * time.Minute)
	if _, ok := get(t, e, "short"); ok {
		t.Fatal("not expired")
	}
	for i := 0; i < 50; i++ {
		put(t, e, "keep", "y")
	}
	before := e.walSize
	if err := e.Compact(); err != nil {
		t.Fatal(err)
	}
	if e.walSize >= before {
		t.Fatalf("compaction did not shrink WAL: %d -> %d", before, e.walSize)
	}
	put(t, e, "after", "z")
	e.Close()

	e = open(t, dir, clock)
	defer e.Close()
	if v, _ := get(t, e, "keep"); v != "y" {
		t.Fatal("lost key after compaction")
	}
	if v, _ := get(t, e, "after"); v != "z" {
		t.Fatal("lost write made after compaction")
	}
}

func TestScanPrefixOrder(t *testing.T) {
	e, _ := Open(Options{InMemory: true})
	defer e.Close()
	for _, k := range []string{"p:c", "p:a", "q:a", "p:b", "o:z"} {
		put(t, e, k, k)
	}
	var got []string
	e.Scan("p:", func(k string, _ []byte) bool { got = append(got, k); return true })
	want := []string{"p:a", "p:b", "p:c"}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("got %v", got)
	}
}

func TestSecondOpenIsLocked(t *testing.T) {
	dir := t.TempDir()
	e, err := Open(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(Options{Dir: dir}); !errors.Is(err, ErrLocked) {
		t.Fatalf("second open: got %v, want ErrLocked", err)
	}
	e.Close()
	e2, err := Open(Options{Dir: dir})
	if err != nil {
		t.Fatalf("reopen after close: %v", err)
	}
	e2.Close()
}
