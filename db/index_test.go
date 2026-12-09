package db

import (
	"errors"
	"fmt"
	"io"
	"testing"
)

func TestIndexLookupsAndMaintenance(t *testing.T) {
	d, _ := OpenMemory()
	defer d.Close()
	for i := 0; i < 50; i++ {
		d.Insert("players", Document{"_id": fmt.Sprint("p", i), "job": []string{"police", "ambulance", "mechanic"}[i%3], "money": i * 100, "stats": map[string]any{"level": i % 5}})
	}
	err := d.Update(func(tx *Tx) error {
		if err := tx.CreateIndex("players", Index{Name: "job", Fields: []string{"job"}}); err != nil {
			return err
		}
		if err := tx.CreateIndex("players", Index{Name: "money", Fields: []string{"money"}}); err != nil {
			return err
		}
		return tx.CreateIndex("players", Index{Name: "level", Fields: []string{"stats.level"}})
	})
	if err != nil {
		t.Fatal(err)
	}
	count := func(filter Document) int {
		t.Helper()
		docs, err := d.Find("players", filter, FindOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return len(docs)
	}
	ids := func(eq []any, lo, hi *Bound, name string) []string {
		var out []string
		d.View(func(tx *Tx) error {
			var err error
			out, err = tx.IndexScan("players", name, eq, lo, hi)
			return err
		})
		return out
	}
	if n := len(ids([]any{"POLICE"}, nil, nil, "job")); n != 17 {
		t.Fatalf("case-insensitive lookup found %d", n)
	}
	if n := count(Document{"job": "police"}); n != 17 {
		t.Fatalf("find by job: %d", n)
	}
	if n := count(Document{"job": "POLICE"}); n != 0 {
		t.Fatalf("find is case-sensitive, got %d", n)
	}
	if n := count(Document{"money": Document{"$gte": 1000, "$lt": 2000}}); n != 10 {
		t.Fatalf("range: %d", n)
	}
	if n := len(ids(nil, &Bound{1000, true}, &Bound{2000, false}, "money")); n != 10 {
		t.Fatalf("range scan: %d", n)
	}
	if n := count(Document{"stats.level": 3}); n != 10 {
		t.Fatalf("nested: %d", n)
	}
	// changes keep the index right
	d.Patch("players", "p0", Document{"job": "mechanic"})
	d.DeleteDoc("players", "p3")
	if n := count(Document{"job": "police"}); n != 15 {
		t.Fatalf("after patch and delete: %d", n)
	}
	if n := len(ids([]any{"police"}, nil, nil, "job")); n != 15 {
		t.Fatalf("index after patch and delete: %d", n)
	}
	// unique
	d.Update(func(tx *Tx) error {
		return tx.CreateIndex("players", Index{Name: "u_money", Fields: []string{"money"}, Unique: true})
	})
	_, err = d.Insert("players", Document{"money": 200})
	var ue *UniqueError
	if !errors.As(err, &ue) || !errors.Is(err, ErrUnique) || ue.ID != "p2" {
		t.Fatalf("duplicate insert: %v", err)
	}
	// a failed write changes nothing
	if n := count(Document{"money": 200}); n != 1 {
		t.Fatalf("money=200 count %d", n)
	}
	// missing values do not collide
	d.Insert("players", Document{"name": "a"})
	if _, err := d.Insert("players", Document{"name": "b"}); err != nil {
		t.Fatalf("two docs without the field: %v", err)
	}
	// unique index on duplicates fails
	err = d.Update(func(tx *Tx) error {
		return tx.CreateIndex("players", Index{Name: "u_job", Fields: []string{"job"}, Unique: true})
	})
	if !errors.Is(err, ErrUnique) {
		t.Fatalf("unique on duplicates: %v", err)
	}
	// drop and truncate remove entries
	d.Update(func(tx *Tx) error { return tx.DropIndex("players", "level") })
	d.Update(func(tx *Tx) error { tx.TruncateCollection("players"); return nil })
	if n := len(ids([]any{"police"}, nil, nil, "job")); n != 0 {
		t.Fatalf("entries left after truncate: %d", n)
	}
	n := 0
	d.eng.Scan("idx\x00", func(string, []byte) bool { n++; return true })
	if n != 0 {
		t.Fatalf("%d index keys left", n)
	}
}

func TestIndexSurvivesBackupRestore(t *testing.T) {
	d, _ := OpenMemory()
	defer d.Close()
	d.Update(func(tx *Tx) error {
		return tx.CreateIndex("cars", Index{Name: "plate", Fields: []string{"plate"}, Unique: true})
	})
	d.Insert("cars", Document{"plate": "AB-12"})
	var buf = new(bytesBuffer)
	if _, _, err := d.Backup(buf); err != nil {
		t.Fatal(err)
	}
	d2, _ := OpenMemory()
	defer d2.Close()
	if _, _, err := d2.Restore(buf, true); err != nil {
		t.Fatal(err)
	}
	if _, err := d2.Insert("cars", Document{"plate": "ab-12"}); !errors.Is(err, ErrUnique) {
		t.Fatalf("unique index not restored: %v", err)
	}
}

func TestIndexValueOrder(t *testing.T) {
	vals := []any{nil, false, true, -5.5, -1, 0, 0.5, 1, 2, int64(9007199254740993), int64(9007199254740994), "", "a", "B", "c"}
	for i := 1; i < len(vals); i++ {
		a, b := string(AppendIndexValue(nil, vals[i-1])), string(AppendIndexValue(nil, vals[i]))
		if a >= b {
			t.Fatalf("%v should sort before %v", vals[i-1], vals[i])
		}
	}
	if string(AppendIndexValue(nil, 1)) != string(AppendIndexValue(nil, 1.0)) {
		t.Fatal("1 and 1.0 differ")
	}
}

type bytesBuffer struct {
	b []byte
	r int
}

func (w *bytesBuffer) Write(p []byte) (int, error) { w.b = append(w.b, p...); return len(p), nil }
func (w *bytesBuffer) Read(p []byte) (int, error) {
	if w.r >= len(w.b) {
		return 0, io.EOF
	}
	n := copy(p, w.b[w.r:])
	w.r += n
	return n, nil
}
