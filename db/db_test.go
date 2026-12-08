package db

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ItsJeDevLucas/duodb/config"
)

func TestDocumentsAndKVShareTransactions(t *testing.T) {
	cfg := config.Default()
	cfg.Storage.Dir = t.TempDir()
	d, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	id, err := d.Insert("players", Document{"name": "Lucas", "job": map[string]any{"name": "police", "grade": 3}, "money": 500})
	if err != nil {
		t.Fatal(err)
	}

	// A failed transaction touching both APIs leaves nothing behind.
	boom := errors.New("boom")
	err = d.Update(func(tx *Tx) error {
		tx.Put("sessions", "lucas", []byte("online"), 0)
		if err := tx.Patch("players", id, Document{"money": 0}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if _, ok, _ := d.Get("sessions", "lucas"); ok {
		t.Fatal("kv write leaked from failed txn")
	}
	doc, _ := d.GetDoc("players", id)
	if doc["money"] != json.Number("500") {
		t.Fatal("doc write leaked from failed txn")
	}
	d.Close()

	// Reopen and check durability and nested patch.
	d, err = Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := d.Patch("players", id, Document{"job.grade": 4}); err != nil {
		t.Fatal(err)
	}
	doc, err = d.GetDoc("players", id)
	if err != nil {
		t.Fatal(err)
	}
	if doc["job"].(map[string]any)["grade"] != json.Number("4") {
		t.Fatalf("nested patch failed: %v", doc)
	}
	colls, _ := d.Collections()
	if len(colls) != 1 || colls[0] != "players" {
		t.Fatalf("collections = %v", colls)
	}
}

func TestFind(t *testing.T) {
	d, _ := OpenMemory()
	defer d.Close()
	for i, name := range []string{"ana", "bob", "cid", "dee"} {
		if _, err := d.Insert("users", Document{"_id": name, "age": 20 + i*10, "admin": i%2 == 0}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Insert("users", Document{"_id": "ana"}); !errors.Is(err, ErrDuplicateID) {
		t.Fatalf("want duplicate error, got %v", err)
	}
	cases := []struct {
		filter Document
		opts   FindOptions
		want   []string
	}{
		{Document{"admin": true}, FindOptions{}, []string{"ana", "cid"}},
		{Document{"age": Document{"$gte": 30, "$lt": 50}}, FindOptions{}, []string{"bob", "cid"}},
		{Document{"_id": Document{"$in": []any{"dee", "bob"}}}, FindOptions{}, []string{"bob", "dee"}},
		{Document{}, FindOptions{Sort: "-age", Limit: 2}, []string{"dee", "cid"}},
		{Document{"missing": Document{"$exists": false}}, FindOptions{Limit: 1}, []string{"ana"}},
	}
	for i, c := range cases {
		got, err := d.Find("users", c.filter, c.opts)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(c.want) {
			t.Fatalf("case %d: got %d docs, want %v", i, len(got), c.want)
		}
		for j := range got {
			if got[j]["_id"] != c.want[j] {
				t.Fatalf("case %d: got %v, want %v", i, got[j]["_id"], c.want[j])
			}
		}
	}
}

func TestKVScan(t *testing.T) {
	d, _ := OpenMemory()
	defer d.Close()
	d.Put("cfg", "a.x", []byte("1"), 0)
	d.Put("cfg", "a.y", []byte("2"), 0)
	d.Put("cfg", "b.z", []byte("3"), 0)
	d.Put("other", "a.q", []byte("4"), 0)
	var keys []string
	d.Scan("cfg", "a.", func(k string, _ []byte) bool { keys = append(keys, k); return true })
	if len(keys) != 2 || keys[0] != "a.x" || keys[1] != "a.y" {
		t.Fatalf("keys = %v", keys)
	}
}

func TestStatsDropAndPaging(t *testing.T) {
	d, _ := OpenMemory()
	defer d.Close()
	for i := 0; i < 5; i++ {
		d.Insert("a", Document{"n": i})
	}
	d.Insert("b", Document{"n": 1})
	d.Put("sess", "x", []byte("1"), 0)
	d.Put("sess", "y", []byte("1"), 0)
	d.Put("cfg", "z", []byte("1"), 0)

	st, err := d.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if st.Documents != 6 || len(st.Collections) != 2 || st.KVKeys != 3 || len(st.Buckets) != 2 || st.Buckets[1].Keys != 2 {
		t.Fatalf("stats = %+v", st)
	}
	page, total, _ := d.FindPage("a", nil, FindOptions{Sort: "n", Skip: 1, Limit: 2})
	if total != 5 || len(page) != 2 || page[0]["n"] != json.Number("1") {
		t.Fatalf("page = %v total = %d", page, total)
	}
	if err := d.DropCollection("a"); err != nil {
		t.Fatal(err)
	}
	if n, _ := d.Count("a"); n != 0 {
		t.Fatal("documents left after drop")
	}
	if err := d.DropCollection("a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("drop missing: %v", err)
	}
	if c, _ := d.Collections(); len(c) != 1 || c[0] != "b" {
		t.Fatalf("collections = %v", c)
	}
}

func TestBackupRestore(t *testing.T) {
	src, _ := OpenMemory()
	defer src.Close()
	src.Insert("players", Document{"_id": "a", "big": json.Number("76561198000000001")})
	src.Insert("cars", Document{"_id": "c1"})
	src.Put("sess", "x", []byte("online"), time.Hour)
	src.Put("cfg", "motd", []byte("hi"), 0)
	var buf bytes.Buffer
	docs, keys, err := src.Backup(&buf)
	if err != nil || docs != 2 || keys != 2 {
		t.Fatalf("backup: %d %d %v", docs, keys, err)
	}

	dst, _ := OpenMemory()
	defer dst.Close()
	dst.Insert("old", Document{"_id": "gone"})
	if _, _, err := dst.Restore(strings.NewReader(buf.String()+"{bad\n"), true); err == nil {
		t.Fatal("invalid line should fail")
	}
	if n, _ := dst.Count("old"); n != 1 {
		t.Fatal("failed restore must change nothing")
	}
	docs, keys, err = dst.Restore(&buf, true)
	if err != nil || docs != 2 || keys != 2 {
		t.Fatalf("restore: %d %d %v", docs, keys, err)
	}
	if n, _ := dst.Count("old"); n != 0 {
		t.Fatal("replace should remove old data")
	}
	doc, _ := dst.GetDoc("players", "a")
	if doc["big"] != json.Number("76561198000000001") {
		t.Fatalf("big number changed: %v", doc["big"])
	}
	_, exp, ok, _ := dst.GetWithExpiry("sess", "x")
	if !ok || exp.IsZero() {
		t.Fatal("expiry lost")
	}
}

func TestLargeIntegersCompareExactly(t *testing.T) {
	d, _ := OpenMemory()
	defer d.Close()
	d.Insert("p", Document{"_id": "a", "sid": json.Number("76561198000000001")})
	d.Insert("p", Document{"_id": "b", "sid": json.Number("76561198000000002")})
	got, _ := d.Find("p", Document{"sid": json.Number("76561198000000002")}, FindOptions{})
	if len(got) != 1 || got[0]["_id"] != "b" {
		t.Fatalf("got %v", got)
	}
	got, _ = d.Find("p", Document{"sid": Document{"$gt": json.Number("76561198000000001")}}, FindOptions{})
	if len(got) != 1 {
		t.Fatalf("$gt got %v", got)
	}
}
