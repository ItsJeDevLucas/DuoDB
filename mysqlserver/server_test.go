package mysqlserver

import (
	"context"
	gosql "database/sql"
	"net"
	"testing"
	"time"

	"github.com/ItsJeDevLucas/duodb/db"
	"github.com/ItsJeDevLucas/duodb/importer"
	sqlpkg "github.com/ItsJeDevLucas/duodb/sql"
	"github.com/go-sql-driver/mysql"
)

func startServer(t *testing.T, cfg Config) string {
	t.Helper()
	d, err := db.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv := New(d, cfg, nil)
	go srv.Serve(ctx, ln)
	t.Cleanup(func() { cancel(); d.Close() })
	return ln.Addr().String()
}

func open(t *testing.T, dsn string) *gosql.DB {
	t.Helper()
	c, err := gosql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestDriverFlow(t *testing.T) {
	addr := startServer(t, Config{})
	for _, interpolate := range []string{"false", "true"} {
		t.Run("interpolate="+interpolate, func(t *testing.T) {
			c := open(t, "root@tcp("+addr+")/es_extended?multiStatements=true&parseTime=true&interpolateParams="+interpolate)
			var v string
			if err := c.QueryRow("SELECT VERSION() as version").Scan(&v); err != nil || v == "" {
				t.Fatalf("version: %q %v", v, err)
			}
			if _, err := c.Exec("SET TRANSACTION ISOLATION LEVEL READ COMMITTED"); err != nil {
				t.Fatal(err)
			}
			tbl := "users_" + interpolate
			if _, err := c.Exec("CREATE TABLE IF NOT EXISTS " + tbl + " (identifier VARCHAR(60) NOT NULL PRIMARY KEY, id INT NOT NULL AUTO_INCREMENT UNIQUE, money BIGINT DEFAULT 0, ratio DOUBLE, price DECIMAL(10,2), is_dead TINYINT(1) DEFAULT 0, skin LONGTEXT, data BLOB, last_seen TIMESTAMP NULL DEFAULT CURRENT_TIMESTAMP)"); err != nil {
				t.Fatal(err)
			}
			res, err := c.Exec("INSERT INTO "+tbl+" (identifier, money, ratio, price, skin, data) VALUES (?, ?, ?, ?, ?, ?)",
				"char1:abc", int64(76561198000000001), 1.5, "12.30", `{"hair":3}`, []byte{0, 1, 2})
			if err != nil {
				t.Fatal(err)
			}
			if id, _ := res.LastInsertId(); id != 1 {
				t.Fatalf("insert id %d", id)
			}
			var (
				ident    string
				id       int64
				money    int64
				ratio    float64
				price    string
				dead     bool
				skin     string
				data     []byte
				lastSeen time.Time
			)
			err = c.QueryRow("SELECT identifier, id, money, ratio, price, is_dead, skin, data, last_seen FROM "+tbl+" WHERE identifier = ?", "CHAR1:ABC").
				Scan(&ident, &id, &money, &ratio, &price, &dead, &skin, &data, &lastSeen)
			if err != nil {
				t.Fatal(err)
			}
			if ident != "char1:abc" || id != 1 || money != 76561198000000001 || ratio != 1.5 || price != "12.30" || dead || skin != `{"hair":3}` || string(data) != "\x00\x01\x02" || lastSeen.IsZero() {
				t.Fatalf("row: %v %v %v %v %v %v %v %v %v", ident, id, money, ratio, price, dead, skin, data, lastSeen)
			}
			res, err = c.Exec("UPDATE "+tbl+" SET money = money + ? WHERE identifier = ?", 5, "char1:abc")
			if err != nil {
				t.Fatal(err)
			}
			if n, _ := res.RowsAffected(); n != 1 {
				t.Fatalf("affected %d", n)
			}
			// transaction
			tx, err := c.Begin()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec("INSERT INTO "+tbl+" (identifier) VALUES (?)", "char1:tx"); err != nil {
				t.Fatal(err)
			}
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			var n int
			if err := c.QueryRow("SELECT COUNT(*) FROM " + tbl).Scan(&n); err != nil || n != 1 {
				t.Fatalf("count after rollback: %d %v", n, err)
			}
			// duplicate key error code
			_, err = c.Exec("INSERT INTO "+tbl+" (identifier) VALUES (?)", "char1:abc")
			if me, ok := err.(*mysql.MySQLError); !ok || me.Number != 1062 {
				t.Fatalf("want 1062, got %v", err)
			}
			// NULL handling and multi statements
			rows, err := c.Query("SELECT NULL, 1; SELECT 'x'")
			if err != nil {
				t.Fatal(err)
			}
			var a gosql.NullString
			var b int
			rows.Next()
			if err := rows.Scan(&a, &b); err != nil || a.Valid || b != 1 {
				t.Fatalf("null row: %v %v %v", a, b, err)
			}
			if !rows.NextResultSet() || !rows.Next() {
				t.Fatal("no second result set")
			}
			var x string
			rows.Scan(&x)
			rows.Close()
			if x != "x" {
				t.Fatalf("second result %q", x)
			}
		})
	}
}

func TestPassword(t *testing.T) {
	addr := startServer(t, Config{User: "fivem", Password: "s3cret"})
	c := open(t, "fivem:s3cret@tcp("+addr+")/es_extended")
	if err := c.Ping(); err != nil {
		t.Fatalf("good password: %v", err)
	}
	bad := open(t, "fivem:nope@tcp("+addr+")/es_extended")
	err := bad.Ping()
	if me, ok := err.(*mysql.MySQLError); !ok || me.Number != 1045 {
		t.Fatalf("want 1045, got %v", err)
	}
}

// TestImportRoundTrip imports from a DuoDB MySQL server into a second
// database, which exercises SHOW CREATE TABLE and information_schema the way
// the importer uses them against MySQL/MariaDB.
func TestImportRoundTrip(t *testing.T) {
	addr := startServer(t, Config{})
	c := open(t, "root@tcp("+addr+")/es_extended")
	for _, q := range []string{
		"CREATE TABLE users (identifier VARCHAR(60) NOT NULL PRIMARY KEY, id INT NOT NULL AUTO_INCREMENT UNIQUE, is_dead TINYINT(1) DEFAULT 0, accounts LONGTEXT, data BLOB)",
		"INSERT INTO users (identifier, accounts, data) VALUES ('Char1:A', '{\"bank\":5}', x'00ff'), ('char1:b', NULL, NULL)",
	} {
		if _, err := c.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	dst, err := db.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	src, err := importer.Open(context.Background(), "mysql://root@"+addr+"/es_extended")
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	sum, err := importer.Run(context.Background(), dst, src, importer.Options{ParseJSONText: true}, nil)
	if err != nil || sum.Documents != 2 {
		t.Fatalf("import: %+v %v", sum, err)
	}
	s := sqlpkg.NewSession(dst, "root")
	defer s.Close()
	res, err := s.Exec("SELECT identifier, id, is_dead, HEX(data) FROM users WHERE identifier = 'CHAR1:A'", nil)
	if err != nil || len(res[0].Rows) != 1 {
		t.Fatalf("select: %v %v", res, err)
	}
	row := res[0].Rows[0]
	if row[0] != "Char1:A" || row[1] != int64(1) || row[2] != int64(0) || row[3] != "00FF" {
		t.Fatalf("row %#v", row)
	}
	res, err = s.Exec("INSERT INTO users (identifier) VALUES ('char1:c')", nil)
	if err != nil || res[0].InsertID != 3 {
		t.Fatalf("auto increment after import: %v %v", res, err)
	}
}

func TestTransactionLockAndTimeout(t *testing.T) {
	addr := startServer(t, Config{TxTimeout: 300 * time.Millisecond})
	c := open(t, "root@tcp("+addr+")/x")
	if _, err := c.Exec("CREATE TABLE t (id INT PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	a, _ := c.Conn(ctx)
	b, _ := c.Conn(ctx)
	defer a.Close()
	defer b.Close()
	if _, err := a.ExecContext(ctx, "BEGIN"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ExecContext(ctx, "INSERT INTO t VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := b.ExecContext(ctx, "INSERT INTO t VALUES (2)")
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("second writer did not wait for the transaction: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := a.ExecContext(ctx, "COMMIT"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// a forgotten transaction is rolled back after the timeout
	if _, err := a.ExecContext(ctx, "BEGIN"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ExecContext(ctx, "INSERT INTO t VALUES (3)"); err != nil {
		t.Fatal(err)
	}
	// readers use a snapshot: no waiting, and no uncommitted rows
	start := time.Now()
	var n int
	if err := b.QueryRowContext(ctx, "SELECT COUNT(*) FROM t").Scan(&n); err != nil || n != 2 {
		t.Fatalf("read during transaction: %d %v", n, err)
	}
	if time.Since(start) > 100*time.Millisecond {
		t.Fatal("reader waited for the writer")
	}
	time.Sleep(450 * time.Millisecond)
	if err := b.QueryRowContext(ctx, "SELECT COUNT(*) FROM t").Scan(&n); err != nil || n != 2 {
		t.Fatalf("after timeout: %d %v", n, err)
	}
	_, err := a.ExecContext(ctx, "INSERT INTO t VALUES (4)")
	if me, ok := err.(*mysql.MySQLError); !ok || me.Number != 1205 {
		t.Fatalf("want 1205 after timeout, got %v", err)
	}
}
