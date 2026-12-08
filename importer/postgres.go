package importer

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/ItsJeDevLucas/duodb/db"
	"github.com/jackc/pgx/v5"
)

type pgSource struct {
	conn *pgx.Conn
	name string
}

func openPostgres(ctx context.Context, u *url.URL) (Source, error) {
	if strings.TrimPrefix(u.Path, "/") == "" {
		return nil, fmt.Errorf("add the database name to the URL, e.g. postgres://postgres@127.0.0.1:5432/mydb")
	}
	q := u.Query()
	if q.Get("sslmode") == "" {
		q.Set("sslmode", "prefer")
		u.RawQuery = q.Encode()
	}
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		return nil, fmt.Errorf("cannot connect to PostgreSQL: %w", err)
	}
	return &pgSource{conn: conn, name: strings.TrimPrefix(u.Path, "/")}, nil
}

func (s *pgSource) Kind() string     { return "postgres" }
func (s *pgSource) Database() string { return s.name }
func (s *pgSource) Close() error     { return s.conn.Close(context.Background()) }

// Tables in the public schema keep their name; others are "schema.table".
func (s *pgSource) Tables(ctx context.Context) ([]Table, error) {
	rows, err := s.conn.Query(ctx, `SELECT table_schema, table_name FROM information_schema.tables
		WHERE table_type = 'BASE TABLE' AND table_schema NOT IN ('pg_catalog', 'information_schema')
		ORDER BY table_schema <> 'public', table_schema, table_name`)
	if err != nil {
		return nil, err
	}
	type st struct{ schema, name string }
	var list []st
	for rows.Next() {
		var a st
		if err := rows.Scan(&a.schema, &a.name); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, a)
	}
	rows.Close()
	out := make([]Table, 0, len(list))
	for _, t := range list {
		name := t.name
		if t.schema != "public" {
			name = t.schema + "." + t.name
		}
		var c int64
		if err := s.conn.QueryRow(ctx, "SELECT COUNT(*) FROM "+pgIdent(name)).Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, Table{Name: name, Rows: c, Collection: CollectionName("", name)})
	}
	return out, nil
}

func pgIdent(name string) string {
	schema, table := "public", name
	if i := strings.IndexByte(name, '.'); i >= 0 {
		schema, table = name[:i], name[i+1:]
	}
	return pgx.Identifier{schema, table}.Sanitize()
}

func (s *pgSource) primaryKey(ctx context.Context, name string) ([]string, error) {
	rows, err := s.conn.Query(ctx, `SELECT a.attname FROM pg_index i
		JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = ANY(i.indkey)
		WHERE i.indrelid = $1::regclass AND i.indisprimary
		ORDER BY array_position(i.indkey, a.attnum)`, pgIdent(name))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		cols = append(cols, c)
	}
	return cols, rows.Err()
}

// Read lets PostgreSQL turn each row into JSON (row_to_json), which maps
// numbers, booleans, json/jsonb, arrays and timestamps correctly.
func (s *pgSource) Read(ctx context.Context, table string, opts Options, fn func(string, db.Document) error) error {
	pk, err := s.primaryKey(ctx, table)
	if err != nil {
		return err
	}
	rows, err := s.conn.Query(ctx, "SELECT row_to_json(t)::text FROM "+pgIdent(table)+" t")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return err
		}
		v, err := decodeJSON([]byte(text))
		if err != nil {
			return err
		}
		doc, _ := v.(map[string]any)
		if opts.ParseJSONText {
			for k, x := range doc {
				if str, ok := x.(string); ok {
					doc[k] = maybeJSON(str, true)
				}
			}
		}
		var parts []string
		for _, c := range pk {
			parts = append(parts, idText(doc[c]))
		}
		if err := fn(strings.Join(parts, ":"), doc); err != nil {
			return err
		}
	}
	return rows.Err()
}
