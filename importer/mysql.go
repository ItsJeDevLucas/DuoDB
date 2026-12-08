package importer

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/ItsJeDevLucas/duodb/db"
	"github.com/go-sql-driver/mysql"
)

type mysqlSource struct {
	conn *sql.DB
	name string
}

func openMySQL(ctx context.Context, u *url.URL) (Source, error) {
	cfg := mysql.NewConfig()
	cfg.Net = "tcp"
	cfg.Addr = u.Host
	if u.Port() == "" {
		cfg.Addr = u.Hostname() + ":3306"
	}
	if u.User != nil {
		cfg.User = u.User.Username()
		cfg.Passwd, _ = u.User.Password()
	}
	cfg.DBName = strings.TrimPrefix(u.Path, "/")
	if cfg.DBName == "" {
		return nil, fmt.Errorf("add the database name to the URL, e.g. mysql://root@127.0.0.1:3306/es_extended")
	}
	cfg.Params = map[string]string{"charset": "utf8mb4"}
	for k, v := range u.Query() {
		cfg.Params[k] = v[0]
	}
	conn, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		return nil, err
	}
	if err := conn.PingContext(ctx); err != nil {
		conn.Close()
		return nil, fmt.Errorf("cannot connect to MySQL/MariaDB: %w", err)
	}
	return &mysqlSource{conn: conn, name: cfg.DBName}, nil
}

func (s *mysqlSource) Kind() string     { return "mysql" }
func (s *mysqlSource) Database() string { return s.name }
func (s *mysqlSource) Close() error     { return s.conn.Close() }

func quoteMySQL(name string) string { return "`" + strings.ReplaceAll(name, "`", "``") + "`" }

func (s *mysqlSource) Tables(ctx context.Context) ([]Table, error) {
	rows, err := s.conn.QueryContext(ctx, `SELECT TABLE_NAME FROM information_schema.TABLES
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_TYPE = 'BASE TABLE' ORDER BY TABLE_NAME`)
	if err != nil {
		return nil, err
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return nil, err
		}
		names = append(names, n)
	}
	rows.Close()
	out := make([]Table, 0, len(names))
	for _, n := range names {
		var c int64
		if err := s.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+quoteMySQL(n)).Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, Table{Name: n, Rows: c, Collection: CollectionName("", n)})
	}
	return out, nil
}

func (s *mysqlSource) primaryKey(ctx context.Context, table string) ([]string, error) {
	rows, err := s.conn.QueryContext(ctx, `SELECT COLUMN_NAME FROM information_schema.KEY_COLUMN_USAGE
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND CONSTRAINT_NAME = 'PRIMARY'
		ORDER BY ORDINAL_POSITION`, table)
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

// TableSchema returns the CREATE TABLE statement of table, so DuoDB can keep
// the column types, keys and AUTO_INCREMENT for SQL clients like oxmysql.
func (s *mysqlSource) TableSchema(ctx context.Context, table string) (string, error) {
	var name, ddl string
	err := s.conn.QueryRowContext(ctx, "SHOW CREATE TABLE "+quoteMySQL(table)).Scan(&name, &ddl)
	return ddl, err
}

func (s *mysqlSource) Read(ctx context.Context, table string, opts Options, fn func(string, db.Document) error) error {
	pk, err := s.primaryKey(ctx, table)
	if err != nil {
		return err
	}
	rows, err := s.conn.QueryContext(ctx, "SELECT * FROM "+quoteMySQL(table))
	if err != nil {
		return err
	}
	defer rows.Close()
	types, err := rows.ColumnTypes()
	if err != nil {
		return err
	}
	raw := make([]sql.RawBytes, len(types))
	ptrs := make([]any, len(types))
	for i := range raw {
		ptrs[i] = &raw[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		doc := make(db.Document, len(types))
		for i, t := range types {
			doc[t.Name()] = mysqlValue(t.DatabaseTypeName(), raw[i], opts.ParseJSONText, opts.rawBinary)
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

func mysqlValue(typ string, b sql.RawBytes, parseJSON, rawBinary bool) any {
	if b == nil {
		return nil
	}
	s := string(b)
	switch strings.ToUpper(typ) {
	case "TINYINT", "SMALLINT", "MEDIUMINT", "INT", "INTEGER", "BIGINT", "YEAR",
		"UNSIGNED TINYINT", "UNSIGNED SMALLINT", "UNSIGNED MEDIUMINT", "UNSIGNED INT", "UNSIGNED BIGINT",
		"DECIMAL", "FLOAT", "DOUBLE":
		if json.Valid(b) {
			return json.Number(s)
		}
		return s
	case "JSON":
		if v, err := decodeJSON(b); err == nil {
			return v
		}
		return s
	case "BIT":
		var n uint64
		for _, c := range b {
			n = n<<8 | uint64(c)
		}
		return json.Number(fmt.Sprint(n))
	case "BLOB", "TINYBLOB", "MEDIUMBLOB", "LONGBLOB", "BINARY", "VARBINARY", "GEOMETRY":
		if rawBinary {
			return append([]byte(nil), b...)
		}
		if utf8.Valid(b) {
			return maybeJSON(s, parseJSON)
		}
		return base64.StdEncoding.EncodeToString(b)
	}
	return maybeJSON(s, parseJSON)
}
