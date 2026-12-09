package sql

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ItsJeDevLucas/duodb/db"
)

// ServerVersion is what VERSION() and the MySQL handshake report. Clients
// such as oxmysql read the major version from it, so it looks like MySQL 8.
const ServerVersion = "8.0.36-DuoDB"

// DefaultTxTimeout is how long a transaction may stay open without a new
// statement before DuoDB rolls it back. An open transaction holds the write
// lock, so a client that forgets COMMIT would otherwise block everyone.
const DefaultTxTimeout = 60 * time.Second

var likeMu sync.Mutex

// ColumnInfo describes one column of a result set.
type ColumnInfo struct {
	Name     string
	OrgName  string
	Table    string
	OrgTable string
	Type     string // SQL base type in upper case, "" when unknown, "NULL" for only NULLs
	Len      int
	Scale    int
	Unsigned bool
	NotNull  bool
	PK       bool
	Unique   bool
	AutoInc  bool
}

// Result is what one statement returns: rows for queries, counts otherwise.
type Result struct {
	Columns  []ColumnInfo // nil for statements that return no rows
	Rows     [][]Value
	Affected uint64 // rows changed
	Matched  uint64 // rows found by UPDATE, reported when the client asks for found rows
	InsertID uint64
	Info     string
	Warnings uint16
}

// IsQuery reports whether the result has a result set.
func (r *Result) IsQuery() bool { return r.Columns != nil }

// Session is one client connection: its variables, current database and
// open transaction. A Session is safe for use by one connection at a time;
// it locks itself so the transaction timer can roll back between statements.
type Session struct {
	ID           uint32
	User         string
	DB           string // current database name; DuoDB has one namespace and accepts any name
	Host         string
	LastInsertID uint64
	TxTimeout    time.Duration

	rowCount  int64
	foundRows int64

	store    *db.DB
	mu       sync.Mutex
	vars     map[string]Value
	tx       *db.Tx
	txTimer  *time.Timer
	txKilled bool
	stmtNow  time.Time
	started  time.Time
	command  atomic.Value // string, for SHOW PROCESSLIST
}

var (
	sessMu   sync.Mutex
	sessions = map[uint32]*Session{}
	nextID   atomic.Uint32
)

// NewSession starts a session on store.
func NewSession(store *db.DB, user string) *Session {
	s := &Session{
		ID:        nextID.Add(1),
		User:      user,
		TxTimeout: DefaultTxTimeout,
		store:     store,
		vars:      map[string]Value{},
		started:   time.Now(),
	}
	s.command.Store("Sleep")
	sessMu.Lock()
	sessions[s.ID] = s
	sessMu.Unlock()
	return s
}

// Close rolls back any open transaction and forgets the session.
func (s *Session) Close() {
	s.mu.Lock()
	s.rollbackLocked()
	s.mu.Unlock()
	sessMu.Lock()
	delete(sessions, s.ID)
	sessMu.Unlock()
}

// Reset drops the transaction and variables, for COM_RESET_CONNECTION.
func (s *Session) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rollbackLocked()
	s.vars = map[string]Value{}
	s.LastInsertID = 0
}

// InTransaction reports whether a transaction is open.
func (s *Session) InTransaction() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tx != nil
}

func (s *Session) now() time.Time {
	if s.stmtNow.IsZero() {
		return time.Now()
	}
	return s.stmtNow
}

func (s *Session) dbName() string {
	if s.DB == "" {
		return "duodb"
	}
	return s.DB
}

// running statements

// run is the state of one statement.
type run struct {
	sess   *Session
	tx     *db.Tx
	args   []Value
	tables map[string]*Table
	subs   map[*Select]*Result
	corr   map[*Select]bool
	uniq   map[string]map[string]string // per table and key: key value -> _id
}

func (r *run) table(name string) (*Table, error) {
	if strings.Contains(name, ".") {
		low := strings.ToLower(name)
		for _, p := range []string{"information_schema.", "mysql.", "performance_schema.", "sys."} {
			if strings.HasPrefix(low, p) {
				return r.sess.systemTable(r, low[len(p):], strings.TrimSuffix(p, "."))
			}
		}
	}
	coll := resolveName(r.tx, name)
	if t, ok := r.tables[strings.ToLower(coll)]; ok {
		return t, nil
	}
	t, err := getTable(r.tx, coll)
	if err != nil {
		var se *Error
		if errors.As(err, &se) && se.Code == 1146 {
			return nil, errNoTable(r.sess.dbName() + "." + name)
		}
		return nil, err
	}
	if r.tables == nil {
		r.tables = map[string]*Table{}
	}
	r.tables[strings.ToLower(coll)] = t
	return t, nil
}

func (r *run) forget(name string) {
	delete(r.tables, strings.ToLower(name))
	for k := range r.uniq {
		if strings.HasPrefix(k, strings.ToLower(name)+"\x00") {
			delete(r.uniq, k)
		}
	}
}

// Prepared is a parsed statement for COM_STMT_PREPARE.
type Prepared struct {
	SQL    string
	Stmts  []Stmt
	Params int
}

// Prepare parses query for later execution.
func Prepare(query string) (*Prepared, error) {
	stmts, n, err := Parse(query)
	if err != nil {
		return nil, err
	}
	return &Prepared{SQL: query, Stmts: stmts, Params: n}, nil
}

// Exec runs one or more statements. It returns the results of the
// statements that ran; on an error, the results before it and the error.
func (s *Session) Exec(query string, args []Value) ([]*Result, error) {
	p, err := Prepare(query)
	if err != nil {
		return nil, err
	}
	return s.ExecPrepared(p, args)
}

// ExecPrepared runs a statement prepared earlier.
func (s *Session) ExecPrepared(p *Prepared, args []Value) ([]*Result, error) {
	if len(args) < p.Params {
		return nil, sqlErr(1210, "HY000", "Incorrect arguments to mysqld_stmt_execute: %d placeholders, %d values", p.Params, len(args))
	}
	for i, a := range args {
		args[i] = NormalizeValue(a)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.command.Store("Query")
	defer s.command.Store("Sleep")
	if s.txKilled {
		s.txKilled = false
		return nil, sqlErr(1205, "HY000", "Lock wait timeout exceeded; the transaction was open too long without a statement and was rolled back")
	}
	var out []*Result
	for _, st := range p.Stmts {
		s.stmtNow = time.Now()
		res, err := s.execOne(st, args)
		s.stmtNow = time.Time{}
		if err != nil {
			s.rowCount = -1
			return out, err
		}
		if res.IsQuery() {
			s.rowCount = -1
		} else {
			s.rowCount = int64(res.Affected)
		}
		out = append(out, res)
	}
	s.touchTx()
	return out, nil
}

func ok() *Result { return &Result{} }

func readOnly(st Stmt) bool {
	switch st.(type) {
	case *Select:
		return true
	case *Show:
		return true
	}
	return false
}

func isDDL(st Stmt) bool {
	switch st.(type) {
	case *CreateTable, *DropTable, *Truncate, *AlterTable, *CreateDatabase, *DropDatabase, *CreateIndex, *DropIndex:
		return true
	}
	return false
}

func (s *Session) execOne(st Stmt, args []Value) (*Result, error) {
	switch n := st.(type) {
	case *TxStmt:
		switch n.Kind {
		case "BEGIN":
			if s.tx != nil {
				if err := s.commitLocked(); err != nil {
					return nil, err
				}
			}
			return ok(), s.beginLocked()
		case "COMMIT":
			return ok(), s.commitLocked()
		default:
			s.rollbackLocked()
			return ok(), nil
		}
	case *Use:
		s.DB = n.DB
		return ok(), nil
	case *Noop, *CreateDatabase:
		return ok(), nil
	case *DropDatabase:
		return nil, sqlErr(1105, "HY000", "DROP DATABASE is not supported by DuoDB; drop the tables instead")
	}
	if isDDL(st) && s.tx != nil {
		// MySQL commits an open transaction before DDL
		if err := s.commitLocked(); err != nil {
			return nil, err
		}
	}
	if s.tx == nil && s.autocommitOff() {
		if err := s.beginLocked(); err != nil {
			return nil, err
		}
	}
	tx := s.tx
	own := tx == nil
	if own {
		var err error
		// reads outside a transaction use a snapshot and do not wait for writers
		if readOnly(st) {
			tx, err = s.store.BeginRead()
		} else {
			tx, err = s.store.Begin()
		}
		if err != nil {
			return nil, err
		}
	}
	r := &run{sess: s, tx: tx, args: args}
	res, err := r.exec(st)
	if own {
		if err != nil {
			tx.Rollback()
			return nil, err
		}
		if tx.ReadOnly() {
			tx.Rollback()
		} else if err := tx.Commit(); err != nil {
			return nil, err
		}
	}
	return res, err
}

func (r *run) exec(st Stmt) (*Result, error) {
	switch n := st.(type) {
	case *Select:
		res, err := r.selectStmt(n, nil)
		if err == nil {
			r.sess.foundRows = int64(len(res.Rows))
		}
		return res, err
	case *Insert:
		return r.insert(n)
	case *Update:
		return r.update(n)
	case *Delete:
		return r.delete(n)
	case *CreateTable:
		return r.createTable(n)
	case *DropTable:
		return r.dropTable(n)
	case *Truncate:
		return r.truncate(n)
	case *AlterTable:
		return r.alterTable(n)
	case *CreateIndex:
		return r.createIndex(n)
	case *DropIndex:
		return r.dropIndex(n)
	case *Show:
		return r.show(n)
	case *SetStmt:
		return r.set(n)
	}
	return nil, sqlErr(1235, "42000", "This version of DuoDB doesn't yet support this statement")
}

// transactions

func (s *Session) beginLocked() error {
	tx, err := s.store.Begin()
	if err != nil {
		return err
	}
	s.tx = tx
	s.touchTx()
	return nil
}

func (s *Session) touchTx() {
	if s.tx == nil {
		return
	}
	if s.txTimer != nil {
		s.txTimer.Stop()
	}
	tx := s.tx
	s.txTimer = time.AfterFunc(s.TxTimeout, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.tx == tx {
			s.rollbackLocked()
			s.txKilled = true
		}
	})
}

func (s *Session) commitLocked() error {
	if s.tx == nil {
		return nil
	}
	tx := s.tx
	s.tx = nil
	if s.txTimer != nil {
		s.txTimer.Stop()
		s.txTimer = nil
	}
	return tx.Commit()
}

func (s *Session) rollbackLocked() {
	if s.tx == nil {
		return
	}
	s.tx.Rollback()
	s.tx = nil
	if s.txTimer != nil {
		s.txTimer.Stop()
		s.txTimer = nil
	}
}

func (s *Session) autocommitOff() bool {
	v, ok := s.vars["autocommit"]
	if !ok {
		return false
	}
	b, _ := truthy(v)
	return !b
}

// variables

func (s *Session) variable(name string) Value {
	if strings.HasPrefix(name, "@") {
		return s.vars[strings.ToLower(name)]
	}
	name = strings.ToLower(name)
	if v, ok := s.vars[name]; ok {
		return v
	}
	if name == "autocommit" {
		return int64(1)
	}
	if name == "last_insert_id" || name == "identity" {
		return s.LastInsertID
	}
	if name == "timestamp" {
		return s.now().Unix()
	}
	if v, ok := systemVars()[name]; ok {
		return v
	}
	return nil
}

var (
	sysOnce sync.Once
	sysVars map[string]Value
)

func systemVars() map[string]Value {
	sysOnce.Do(func() {
		host, _ := os.Hostname()
		zone, _ := time.Now().Zone()
		sysVars = map[string]Value{
			"version":                         ServerVersion,
			"version_comment":                 "DuoDB",
			"version_compile_os":              "DuoDB",
			"version_compile_machine":         "x86_64",
			"transaction_isolation":           "READ-COMMITTED",
			"tx_isolation":                    "READ-COMMITTED",
			"transaction_read_only":           int64(0),
			"tx_read_only":                    int64(0),
			"max_allowed_packet":              int64(64 << 20),
			"net_buffer_length":               int64(16384),
			"character_set_client":            "utf8mb4",
			"character_set_connection":        "utf8mb4",
			"character_set_results":           "utf8mb4",
			"character_set_server":            "utf8mb4",
			"character_set_database":          "utf8mb4",
			"character_set_system":            "utf8mb3",
			"collation_connection":            "utf8mb4_general_ci",
			"collation_server":                "utf8mb4_general_ci",
			"collation_database":              "utf8mb4_general_ci",
			"sql_mode":                        "STRICT_TRANS_TABLES,NO_ENGINE_SUBSTITUTION",
			"time_zone":                       "SYSTEM",
			"system_time_zone":                zone,
			"lower_case_table_names":          int64(1),
			"lower_case_file_system":          "ON",
			"wait_timeout":                    int64(28800),
			"interactive_timeout":             int64(28800),
			"net_read_timeout":                int64(30),
			"net_write_timeout":               int64(60),
			"lock_wait_timeout":               int64(60),
			"innodb_lock_wait_timeout":        int64(60),
			"license":                         "MIT",
			"sql_select_limit":                uint64(18446744073709551615),
			"auto_increment_increment":        int64(1),
			"auto_increment_offset":           int64(1),
			"hostname":                        host,
			"port":                            int64(3306),
			"init_connect":                    "",
			"performance_schema":              int64(0),
			"query_cache_size":                int64(0),
			"query_cache_type":                "OFF",
			"sql_auto_is_null":                int64(0),
			"sql_safe_updates":                int64(0),
			"foreign_key_checks":              int64(1),
			"unique_checks":                   int64(1),
			"max_connections":                 int64(500),
			"default_storage_engine":          "DuoDB",
			"storage_engine":                  "DuoDB",
			"have_ssl":                        "DISABLED",
			"have_openssl":                    "DISABLED",
			"protocol_version":                int64(10),
			"default_authentication_plugin":   "mysql_native_password",
			"explicit_defaults_for_timestamp": int64(1),
			"group_concat_max_len":            int64(1024),
			"div_precision_increment":         int64(4),
			"time_format":                     "%H:%i:%s",
			"date_format":                     "%Y-%m-%d",
			"datetime_format":                 "%Y-%m-%d %H:%i:%s",
			"read_only":                       int64(0),
			"server_id":                       int64(1),
			"warning_count":                   int64(0),
			"error_count":                     int64(0),
			"session_track_gtids":             "OFF",
			"profiling":                       int64(0),
			"sql_quote_show_create":           int64(1),
			"long_query_time":                 float64(10),
			"slow_query_log":                  "OFF",
			"general_log":                     "OFF",
			"log_bin":                         "OFF",
			"basedir":                         "",
			"datadir":                         "",
			"tmpdir":                          os.TempDir(),
			"secure_file_priv":                nil,
		}
	})
	return sysVars
}

func (r *run) set(n *SetStmt) (*Result, error) {
	ev := &evaluator{run: r}
	sc := &scope{}
	for _, a := range n.Vars {
		var v Value
		if c, isCol := a.Expr.(*Col); isCol && c.Table == "" {
			v = c.Name // SET sql_mode = TRADITIONAL, SET autocommit = ON
			if strings.EqualFold(c.Name, "ON") {
				v = int64(1)
			} else if strings.EqualFold(c.Name, "OFF") {
				v = int64(0)
			}
		} else {
			x, err := ev.eval(a.Expr, sc)
			if err != nil {
				return nil, err
			}
			v = x
		}
		name := strings.ToLower(a.Col)
		if _, isDefault := a.Expr.(*Default); isDefault {
			delete(r.sess.vars, name)
			continue
		}
		if name == "autocommit" {
			if b, _ := truthy(v); b && r.sess.tx != nil && r.sess.autocommitOff() {
				r.sess.vars[name] = int64(1)
				// committing here is not possible while r.tx is in use by this
				// run; it is the session tx, so commit after
				defer func() { _ = r.sess.commitLocked() }()
				continue
			}
			if b, _ := truthy(v); b {
				v = int64(1)
			} else {
				v = int64(0)
			}
		}
		r.sess.vars[name] = v
	}
	return ok(), nil
}

// NormalizeValue converts Go values to the types SQL values use: int64,
// uint64, float64, Dec, string, []byte or nil.
func NormalizeValue(v any) Value {
	switch x := v.(type) {
	case nil, int64, uint64, float64, Dec, string, []byte:
		return x
	case int:
		return int64(x)
	case int8:
		return int64(x)
	case int16:
		return int64(x)
	case int32:
		return int64(x)
	case uint:
		return uint64(x)
	case uint8:
		return uint64(x)
	case uint16:
		return uint64(x)
	case uint32:
		return uint64(x)
	case float32:
		return float64(x)
	case bool:
		return boolVal(x)
	case time.Time:
		return x.Format(dateTimeFmt)
	case json.Number:
		return fromDocUntyped(x)
	}
	return fmt.Sprint(v)
}
