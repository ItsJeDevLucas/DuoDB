package importer

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/ItsJeDevLucas/duodb/db"
)

type fakeSource struct {
	tables map[string][]db.Document
	order  []string
}

func (f *fakeSource) Kind() string     { return "fake" }
func (f *fakeSource) Database() string { return "test" }
func (f *fakeSource) Close() error     { return nil }
func (f *fakeSource) Tables(context.Context) ([]Table, error) {
	var out []Table
	for _, n := range f.order {
		out = append(out, Table{Name: n, Rows: int64(len(f.tables[n]))})
	}
	return out, nil
}
func (f *fakeSource) Read(_ context.Context, table string, _ Options, fn func(string, db.Document) error) error {
	for _, d := range f.tables[table] {
		id, _ := d["id"].(string)
		if err := fn(id, d); err != nil {
			return err
		}
	}
	return nil
}

func newFake() *fakeSource {
	return &fakeSource{
		order: []string{"users", "public.logs"},
		tables: map[string][]db.Document{
			"users":       {{"id": "a", "n": json.Number("76561198000000001")}, {"id": "b"}, {"id": "c"}},
			"public.logs": {{"msg": "x"}, {"msg": "y"}},
		},
	}
}

func TestRunCopiesEverything(t *testing.T) {
	d, _ := db.OpenMemory()
	defer d.Close()
	var finished []string
	sum, err := Run(context.Background(), d, newFake(), Options{Prefix: "old_", BatchSize: 2}, func(p Progress) {
		if p.Finished {
			finished = append(finished, p.Collection)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Tables != 2 || sum.Documents != 5 {
		t.Fatalf("summary %+v", sum)
	}
	if strings.Join(finished, ",") != "old_users,old_public_logs" {
		t.Fatalf("finished %v", finished)
	}
	var got db.Document
	d.Update(func(tx *db.Tx) (err error) { got, err = tx.GetDoc("old_users", "a"); return })
	if got["n"].(json.Number).String() != "76561198000000001" {
		t.Fatalf("big number changed: %v", got["n"])
	}
	if n, _ := d.Count("old_public_logs"); n != 2 {
		t.Fatalf("logs count %d", n)
	}
	// Running again upserts instead of duplicating.
	if _, err := Run(context.Background(), d, newFake(), Options{Prefix: "old_"}, nil); err != nil {
		t.Fatal(err)
	}
	if n, _ := d.Count("old_users"); n != 3 {
		t.Fatalf("users count after rerun %d", n)
	}
}

func TestRunChecksTablesFirst(t *testing.T) {
	d, _ := db.OpenMemory()
	defer d.Close()
	_, err := Run(context.Background(), d, newFake(), Options{Tables: []string{"users", "nope"}}, nil)
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("want missing-table error, got %v", err)
	}
	if cs, _ := d.Collections(); len(cs) != 0 {
		t.Fatalf("nothing should be imported, got %v", cs)
	}
}

func TestRedactAndOpenErrors(t *testing.T) {
	if got := Redact("mysql://root:hunter2@host/db"); strings.Contains(got, "hunter2") {
		t.Fatal(got)
	}
	if _, err := Open(context.Background(), "sqlite://x"); err == nil {
		t.Fatal("want unsupported scheme error")
	}
	if _, err := Open(context.Background(), "not a url"); err == nil {
		t.Fatal("want error")
	}
}

// TestLive runs against real servers when DUODB_TEST_MYSQL, DUODB_TEST_POSTGRES
// or DUODB_TEST_MONGO hold source URLs.
func TestLive(t *testing.T) {
	for _, env := range []string{"DUODB_TEST_MYSQL", "DUODB_TEST_POSTGRES", "DUODB_TEST_MONGO"} {
		url := os.Getenv(env)
		if url == "" {
			continue
		}
		t.Run(env, func(t *testing.T) {
			ctx := context.Background()
			src, err := Open(ctx, url)
			if err != nil {
				t.Fatal(err)
			}
			defer src.Close()
			d, _ := db.OpenMemory()
			defer d.Close()
			sum, err := Run(ctx, d, src, Options{ParseJSONText: true}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if sum.Documents == 0 {
				t.Fatal("imported nothing")
			}
			t.Logf("%s: %+v", src.Kind(), sum)
		})
	}
}
