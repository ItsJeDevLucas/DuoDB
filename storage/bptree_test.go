package storage

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

func checkModel(t *testing.T, e *Engine, model map[string]string) {
	t.Helper()
	for k, v := range model {
		got, ok, err := e.Get(k)
		if err != nil || !ok || string(got) != v {
			t.Fatalf("get %q = %q %v %v, want %q", k, got, ok, err, v)
		}
	}
	var keys []string
	for k := range model {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var got []string
	if err := e.Scan("", func(k string, v []byte) bool {
		got = append(got, k)
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != strings.Join(keys, ",") {
		t.Fatalf("scan has %d keys, want %d", len(got), len(keys))
	}
	if st := e.Stats(); st.Keys != len(model) {
		t.Fatalf("stats keys %d, want %d", st.Keys, len(model))
	}
}

func TestRandomOpsWithCheckpoints(t *testing.T) {
	dir := t.TempDir()
	opts := Options{Dir: dir, Sync: SyncOff, CompactAfterBytes: 32 << 10, CacheBytes: 64 << 10}
	e, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(1))
	model := map[string]string{}
	for round := 0; round < 40; round++ {
		err := e.Update(func(tx *Txn) error {
			for i := 0; i < 200; i++ {
				k := fmt.Sprintf("k%05d", rng.Intn(3000))
				switch rng.Intn(4) {
				case 0:
					tx.Delete(k)
					delete(model, k)
				default:
					n := rng.Intn(200)
					if rng.Intn(50) == 0 {
						n = 20000 // spans several pages
					}
					v := strings.Repeat(string(rune('a'+rng.Intn(26))), n)
					tx.Put(k, []byte(v), 0)
					model[k] = v
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if round%10 == 9 {
			checkModel(t, e, model)
			e.Close()
			if e, err = Open(opts); err != nil {
				t.Fatal(err)
			}
			checkModel(t, e, model)
		}
	}
	if err := e.Compact(); err != nil {
		t.Fatal(err)
	}
	checkModel(t, e, model)
	e.Close()
	if e, err = Open(opts); err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	checkModel(t, e, model)
}

func TestDeleteEverythingShrinksTree(t *testing.T) {
	dir := t.TempDir()
	e, _ := Open(Options{Dir: dir, Sync: SyncOff})
	defer e.Close()
	e.Update(func(tx *Txn) error {
		for i := 0; i < 20000; i++ {
			tx.Put(fmt.Sprintf("doc\x00c\x00%06d", i), bytes.Repeat([]byte("x"), 100), 0)
		}
		return nil
	})
	if err := e.Checkpoint(); err != nil {
		t.Fatal(err)
	}
	big := e.Stats().DataBytes
	e.Update(func(tx *Txn) error {
		for _, k := range tx.ScanKeys("doc\x00") {
			tx.Delete(k)
		}
		return nil
	})
	if err := e.Compact(); err != nil {
		t.Fatal(err)
	}
	st := e.Stats()
	if st.Keys != 0 || st.DataBytes >= big/4 {
		t.Fatalf("after deleting all: %+v (was %d bytes)", st, big)
	}
	put(t, e, "a", "1")
	if v, _ := get(t, e, "a"); v != "1" {
		t.Fatal("write after compaction")
	}
}

func TestSnapshotIsolation(t *testing.T) {
	dir := t.TempDir()
	e, _ := Open(Options{Dir: dir, Sync: SyncOff, CompactAfterBytes: 4 << 10})
	defer e.Close()
	for i := 0; i < 500; i++ {
		put(t, e, fmt.Sprintf("k%04d", i), "old")
	}
	s, err := e.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	// overwrite everything, with several checkpoints in between
	for i := 0; i < 500; i++ {
		put(t, e, fmt.Sprintf("k%04d", i), strings.Repeat("new", 20))
	}
	e.Update(func(tx *Txn) error { tx.Delete("k0001"); return nil })
	n := 0
	s.Scan("k", func(k string, v []byte) bool {
		if string(v) != "old" {
			t.Fatalf("snapshot sees %q at %s", v, k)
		}
		n++
		return true
	})
	if n != 500 {
		t.Fatalf("snapshot saw %d keys", n)
	}
	if v, ok, _ := s.Get("k0001"); !ok || string(v) != "old" {
		t.Fatal("snapshot lost a key deleted later")
	}
	s.Close()
	if _, ok := get(t, e, "k0001"); ok {
		t.Fatal("delete not visible")
	}
}

func TestReadersDoNotBlockOnWriter(t *testing.T) {
	e, _ := Open(Options{Dir: t.TempDir(), Sync: SyncOff})
	defer e.Close()
	put(t, e, "a", "1")
	tx, _ := e.Begin() // holds the write lock
	done := make(chan bool)
	go func() {
		r, err := e.BeginRead()
		if err != nil {
			t.Error(err)
		}
		v, ok := r.Get("a")
		r.Rollback()
		done <- ok && string(v) == "1"
	}()
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("read failed")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("read transaction waited for the writer")
	}
	tx.Rollback()
}

func TestConcurrentReadersAndCheckpoints(t *testing.T) {
	e, _ := Open(Options{Dir: t.TempDir(), Sync: SyncOff, CompactAfterBytes: 16 << 10, CacheBytes: 32 << 10})
	defer e.Close()
	for i := 0; i < 300; i++ {
		put(t, e, fmt.Sprintf("k%04d", i), "0")
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				s, err := e.Snapshot()
				if err != nil {
					t.Error(err)
					return
				}
				// every key holds the same round number inside one snapshot
				var first string
				n := 0
				s.Scan("k", func(k string, v []byte) bool {
					if first == "" {
						first = string(v)
					} else if string(v) != first {
						t.Errorf("torn snapshot: %s=%s, first %s", k, v, first)
						return false
					}
					n++
					return true
				})
				if n != 300 {
					t.Errorf("snapshot saw %d keys", n)
				}
				s.Close()
			}
		}()
	}
	for round := 1; round <= 30; round++ {
		v := fmt.Sprint(round)
		e.Update(func(tx *Txn) error {
			for i := 0; i < 300; i++ {
				tx.Put(fmt.Sprintf("k%04d", i), []byte(v), 0)
			}
			return nil
		})
	}
	close(stop)
	wg.Wait()
}

func TestOldWALIsMigrated(t *testing.T) {
	dir := t.TempDir()
	// a v0.3 data dir has only wal.log
	var ops []*op
	for i := 0; i < 1000; i++ {
		ops = append(ops, &op{kind: opPut, key: fmt.Sprintf("k%04d", i), val: []byte("v")})
	}
	p := encodeOps(ops)
	frame := make([]byte, 8)
	putU32 := func(b []byte, v uint32) { b[0], b[1], b[2], b[3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24) }
	putU32(frame[0:], uint32(len(p)))
	putU32(frame[4:], crcOf(p))
	os.WriteFile(filepath.Join(dir, walName), append(frame, p...), 0o644)

	e, err := Open(Options{Dir: dir, CompactAfterBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	if e.Stats().LogBytes != 0 {
		t.Fatal("old WAL not moved into data.db on open")
	}
	e.Close()
	e, _ = Open(Options{Dir: dir})
	defer e.Close()
	if e.Stats().Keys != 1000 {
		t.Fatalf("keys after migration: %d", e.Stats().Keys)
	}
	if v, _ := get(t, e, "k0999"); v != "v" {
		t.Fatal("migrated value lost")
	}
}

func TestDamagedPageIsReported(t *testing.T) {
	dir := t.TempDir()
	e, _ := Open(Options{Dir: dir})
	put(t, e, "a", "1")
	e.Checkpoint()
	e.Close()
	path := filepath.Join(dir, dataName)
	b, _ := os.ReadFile(path)
	b[2*pageSize+hdrSize+1] ^= 0xFF // first tree page
	os.WriteFile(path, b, 0o644)
	e, err := Open(Options{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if _, _, err := e.Get("a"); err == nil {
		t.Fatal("damaged page read without error")
	}
}

func TestTTLSurvivesCheckpoint(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1000, 0)
	clock := func() time.Time { return now }
	e := open(t, dir, clock)
	e.Update(func(tx *Txn) error { tx.Put("s", []byte("x"), time.Minute); return nil })
	e.Checkpoint()
	e.Close()
	e = open(t, dir, clock)
	defer e.Close()
	if _, ok := get(t, e, "s"); !ok {
		t.Fatal("ttl key lost")
	}
	now = now.Add(2 * time.Minute)
	if _, ok := get(t, e, "s"); ok {
		t.Fatal("ttl key did not expire after checkpoint")
	}
	e.Compact()
	if e.Stats().Keys != 0 {
		t.Fatalf("expired key not cleaned: %d", e.Stats().Keys)
	}
}

func BenchmarkGetFromDisk(b *testing.B) {
	e, _ := Open(Options{Dir: b.TempDir(), Sync: SyncOff, CacheBytes: 1 << 20})
	defer e.Close()
	const n = 200000
	e.Update(func(tx *Txn) error {
		for i := 0; i < n; i++ {
			tx.Put(fmt.Sprintf("doc\x00users\x00%08d", i), bytes.Repeat([]byte("v"), 200), 0)
		}
		return nil
	})
	e.Checkpoint()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok, _ := e.Get(fmt.Sprintf("doc\x00users\x00%08d", i*7919%n)); !ok {
			b.Fatal("missing")
		}
	}
}

func copyDir(t *testing.T, from string) string {
	to := t.TempDir()
	for _, name := range []string{dataName, walName} {
		b, err := os.ReadFile(filepath.Join(from, name))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(to, name), b, 0o644)
	}
	return to
}

func TestCrashDuringCheckpoint(t *testing.T) {
	dir := t.TempDir()
	e, _ := Open(Options{Dir: dir, Sync: SyncAlways, CompactAfterBytes: 1 << 30})
	model := map[string]string{}
	for round := 0; round < 3; round++ {
		e.Update(func(tx *Txn) error {
			for i := 0; i < 2000; i++ {
				k := fmt.Sprintf("k%05d", (i*7+round*13)%2500)
				if i%9 == 0 {
					tx.Delete(k)
					delete(model, k)
					continue
				}
				v := fmt.Sprintf("r%d-%d", round, i)
				tx.Put(k, []byte(v), 0)
				model[k] = v
			}
			return nil
		})
		copies := map[string]string{}
		testHook = func(point string) { copies[point] = copyDir(t, dir) }
		if err := e.Checkpoint(); err != nil {
			t.Fatal(err)
		}
		testHook = nil
		if len(copies) != 2 {
			t.Fatalf("hook saw %d points", len(copies))
		}
		for point, d := range copies {
			c, err := Open(Options{Dir: d})
			if err != nil {
				t.Fatalf("%s: %v", point, err)
			}
			checkModel(t, c, model)
			c.Close()
		}
	}
	e.Close()
}
