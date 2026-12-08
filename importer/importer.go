// Package importer copies tables and collections from other databases into
// DuoDB: MySQL and MariaDB, PostgreSQL, and MongoDB.
//
// Every table or collection becomes a DuoDB collection and every row a
// document. Primary keys become _id. Text columns that hold JSON (common in
// FiveM/ESX schemas, e.g. users.accounts) can be turned into real objects.
package importer

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/ItsJeDevLucas/duodb/db"
	sqlx "github.com/ItsJeDevLucas/duodb/sql"
)

// Table describes one source table or collection.
type Table struct {
	Name       string `json:"name"`
	Rows       int64  `json:"rows"`
	Collection string `json:"collection"` // suggested DuoDB collection name
}

// Source is an open connection to another database.
type Source interface {
	Kind() string     // "mysql", "postgres" or "mongodb"
	Database() string // database name
	Tables(ctx context.Context) ([]Table, error)
	// Read calls fn for every row of table. id is the primary key as text,
	// or "" when the table has none.
	Read(ctx context.Context, table string, opts Options, fn func(id string, doc db.Document) error) error
	Close() error
}

// Open connects to the database described by a URL:
//
//	mysql://user:pass@host:3306/dbname    (also mariadb://)
//	postgres://user:pass@host:5432/dbname (also postgresql://)
//	mongodb://user:pass@host:27017/dbname (also mongodb+srv://)
func Open(ctx context.Context, source string) (Source, error) {
	u, err := url.Parse(strings.TrimSpace(source))
	if err != nil || u.Scheme == "" {
		return nil, errors.New("the source must be a URL like mysql://user:pass@host:3306/dbname")
	}
	switch strings.ToLower(u.Scheme) {
	case "mysql", "mariadb":
		return openMySQL(ctx, u)
	case "postgres", "postgresql":
		return openPostgres(ctx, u)
	case "mongodb", "mongodb+srv":
		return openMongo(ctx, u)
	}
	return nil, fmt.Errorf("unsupported source %q: use mysql://, mariadb://, postgres:// or mongodb://", u.Scheme)
}

// Redact hides the password in a source URL, for logs and errors.
func Redact(source string) string {
	u, err := url.Parse(source)
	if err != nil || u.User == nil {
		return source
	}
	if _, has := u.User.Password(); has {
		u.User = url.UserPassword(u.User.Username(), "xxxxx")
	}
	return u.String()
}

// Options controls an import.
type Options struct {
	Tables        []string // empty means all
	Prefix        string   // put before each collection name
	Replace       bool     // drop each target collection first
	ParseJSONText bool     // turn text columns that contain JSON objects/arrays into objects
	BatchSize     int      // rows per transaction, default 1000

	rawBinary bool // binary columns as []byte, set when the table schema is kept
}

// SchemaSource is a Source that can describe a table as SQL. The import
// then keeps the table definition (column types, keys, AUTO_INCREMENT), so
// SQL clients such as oxmysql see the same table they had before.
type SchemaSource interface {
	TableSchema(ctx context.Context, table string) (string, error)
}

// Progress is reported after every batch and at the end of each table.
type Progress struct {
	Table      string `json:"table"`
	Collection string `json:"collection"`
	Done       int64  `json:"done"`
	Total      int64  `json:"total"`
	Finished   bool   `json:"finished,omitempty"`
}

// Summary is the result of an import.
type Summary struct {
	Tables    int   `json:"tables"`
	Documents int64 `json:"documents"`
}

// CollectionName turns a source table name into a valid DuoDB collection name.
func CollectionName(prefix, table string) string {
	return prefix + strings.NewReplacer(".", "_", "\x00", "").Replace(table)
}

// Run copies the selected tables from src into d.
func Run(ctx context.Context, d *db.DB, src Source, opts Options, progress func(Progress)) (Summary, error) {
	if opts.BatchSize <= 0 {
		opts.BatchSize = 1000
	}
	if progress == nil {
		progress = func(Progress) {}
	}
	all, err := src.Tables(ctx)
	if err != nil {
		return Summary{}, err
	}
	want := map[string]bool{}
	for _, t := range opts.Tables {
		want[t] = true
	}
	if len(want) > 0 {
		have := map[string]bool{}
		for _, t := range all {
			have[t.Name] = true
		}
		var missing []string
		for _, t := range opts.Tables {
			if !have[t] {
				missing = append(missing, t)
			}
		}
		if len(missing) > 0 {
			return Summary{}, fmt.Errorf("not found in the source: %s", strings.Join(missing, ", "))
		}
	}
	var sum Summary
	for _, t := range all {
		if len(want) > 0 && !want[t.Name] {
			continue
		}
		coll := CollectionName(opts.Prefix, t.Name)
		if opts.Replace {
			if err := d.DropCollection(coll); err != nil && !errors.Is(err, db.ErrNotFound) {
				return sum, err
			}
		}
		p := Progress{Table: t.Name, Collection: coll, Total: t.Rows}
		progress(p)
		topts := opts
		var schema *sqlx.Table
		if ss, ok := src.(SchemaSource); ok {
			if ddl, err := ss.TableSchema(ctx, t.Name); err == nil {
				if st, err := sqlx.ParseCreateTable(ddl); err == nil {
					schema = st
					topts.rawBinary = true
					if err := d.Update(func(tx *db.Tx) error { return sqlx.SaveTable(tx, coll, st) }); err != nil {
						return sum, fmt.Errorf("%s: %w", t.Name, err)
					}
				}
			}
		}
		type row struct {
			id  string
			doc db.Document
		}
		batch := make([]row, 0, opts.BatchSize)
		var n int64
		flush := func() error {
			if len(batch) == 0 {
				return nil
			}
			err := d.Update(func(tx *db.Tx) error {
				for _, r := range batch {
					if err := tx.Upsert(coll, r.id, r.doc); err != nil {
						return err
					}
				}
				return nil
			})
			batch = batch[:0]
			p.Done = n
			progress(p)
			return err
		}
		err := src.Read(ctx, t.Name, topts, func(id string, doc db.Document) error {
			n++
			if schema != nil {
				sid, sdoc, err := sqlx.RowDocument(schema, doc)
				if err != nil {
					return err
				}
				id, doc = sid, sdoc
			}
			if id == "" {
				id = fmt.Sprintf("%s-%d", t.Name, n)
			}
			batch = append(batch, row{id, doc})
			if len(batch) >= opts.BatchSize {
				return flush()
			}
			return ctx.Err()
		})
		if err == nil {
			err = flush()
		}
		if err != nil {
			return sum, fmt.Errorf("%s: %w", t.Name, err)
		}
		p.Done, p.Finished = n, true
		if p.Total < n {
			p.Total = n
		}
		progress(p)
		sum.Tables++
		sum.Documents += n
	}
	return sum, nil
}
