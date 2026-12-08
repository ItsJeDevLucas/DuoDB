// Package mysqlserver speaks the MySQL client/server protocol on top of the
// DuoDB SQL engine, so MySQL drivers and tools (oxmysql, mysql2, HeidiSQL,
// the mysql command line) can connect to DuoDB unchanged.
package mysqlserver

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ItsJeDevLucas/duodb/db"
	"github.com/ItsJeDevLucas/duodb/sql"
)

// capability flags
const (
	clientLongPassword     = 1
	clientFoundRows        = 2
	clientLongFlag         = 4
	clientConnectWithDB    = 8
	clientNoSchema         = 16
	clientIgnoreSpace      = 256
	clientProtocol41       = 512
	clientInteractive      = 1024
	clientSSL              = 2048
	clientIgnoreSIGPIPE    = 4096
	clientTransactions     = 8192
	clientSecureConn       = 32768
	clientMultiStatements  = 1 << 16
	clientMultiResults     = 1 << 17
	clientPSMultiResults   = 1 << 18
	clientPluginAuth       = 1 << 19
	clientConnectAttrs     = 1 << 20
	clientPluginAuthLenEnc = 1 << 21
)

const serverCaps = clientLongPassword | clientFoundRows | clientLongFlag | clientConnectWithDB | clientNoSchema |
	clientIgnoreSpace | clientProtocol41 | clientInteractive | clientIgnoreSIGPIPE | clientTransactions |
	clientSecureConn | clientMultiStatements | clientMultiResults | clientPSMultiResults | clientPluginAuth |
	clientConnectAttrs | clientPluginAuthLenEnc

// status flags
const (
	statusInTrans     = 1
	statusAutocommit  = 2
	statusMoreResults = 8
)

const (
	charsetUTF8MB4 = 45
	charsetBinary  = 63
)

// Config is how the server accepts connections.
type Config struct {
	Addr string
	// User and Password are the login. With an empty Password any user
	// name and password are accepted, so only do that on 127.0.0.1.
	User     string
	Password string
	// TxTimeout rolls back a transaction that sees no statement for this
	// long; 0 means sql.DefaultTxTimeout.
	TxTimeout time.Duration
}

// Server accepts MySQL connections for one database.
type Server struct {
	db  *db.DB
	cfg Config
	log *slog.Logger

	mu    sync.Mutex
	ln    net.Listener
	conns map[net.Conn]bool
}

// New makes a server. Call Serve to start it.
func New(d *db.DB, cfg Config, log *slog.Logger) *Server {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Server{db: d, cfg: cfg, log: log, conns: map[net.Conn]bool{}}
}

// ListenAndServe listens on cfg.Addr and serves until ctx is done.
func (s *Server) ListenAndServe(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return err
	}
	return s.Serve(ctx, ln)
}

// Serve accepts connections on ln until ctx is done or ln fails.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	s.mu.Lock()
	s.ln = ln
	s.mu.Unlock()
	go func() {
		<-ctx.Done()
		s.Close()
	}()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			return err
		}
		s.mu.Lock()
		s.conns[c] = true
		s.mu.Unlock()
		go func() {
			defer func() {
				if r := recover(); r != nil {
					s.log.Error("mysql connection panic", "err", r)
				}
				c.Close()
				s.mu.Lock()
				delete(s.conns, c)
				s.mu.Unlock()
			}()
			s.handle(c)
		}()
	}
}

// Close stops listening and closes all connections.
func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln != nil {
		s.ln.Close()
	}
	for c := range s.conns {
		c.Close()
	}
}

// conn is one client connection.
type conn struct {
	srv     *Server
	nc      net.Conn
	p       *pconn
	sess    *sql.Session
	caps    uint32
	stmts   map[uint32]*stmt
	nextStm uint32
}

type stmt struct {
	id       uint32
	prep     *sql.Prepared
	types    []uint16 // param types from the last execute (type | unsigned<<8... see below)
	longData map[int][]byte
}

func (s *Server) handle(nc net.Conn) {
	c := &conn{
		srv:   s,
		nc:    nc,
		p:     &pconn{r: bufio.NewReaderSize(nc, 16<<10), w: bufio.NewWriterSize(nc, 16<<10)},
		stmts: map[uint32]*stmt{},
	}
	c.sess = sql.NewSession(s.db, "")
	if s.cfg.TxTimeout > 0 {
		c.sess.TxTimeout = s.cfg.TxTimeout
	}
	defer c.sess.Close()
	if host, _, err := net.SplitHostPort(nc.RemoteAddr().String()); err == nil {
		c.sess.Host = host
	}
	if err := c.handshake(); err != nil {
		if !errors.Is(err, io.EOF) {
			s.log.Debug("mysql handshake failed", "remote", nc.RemoteAddr(), "err", err)
		}
		return
	}
	s.log.Debug("mysql client connected", "remote", nc.RemoteAddr(), "user", c.sess.User, "db", c.sess.DB)
	for {
		pkt, err := c.p.readPacket()
		if err != nil {
			return
		}
		if len(pkt) == 0 {
			continue
		}
		quit, err := c.dispatch(pkt)
		if err == nil {
			err = c.p.flush()
		}
		if quit || err != nil {
			return
		}
	}
}

// ---- handshake -------------------------------------------------------------------------

func scramble() []byte {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	for i := range b { // printable, no NUL, like MySQL
		b[i] = b[i]&0x7f | 1
		if b[i] == '$' {
			b[i] = '#'
		}
	}
	return b
}

// nativePassword computes SHA1(pw) XOR SHA1(salt + SHA1(SHA1(pw))).
func nativePassword(salt []byte, pw string) []byte {
	if pw == "" {
		return nil
	}
	h1 := sha1.Sum([]byte(pw))
	h2 := sha1.Sum(h1[:])
	h := sha1.New()
	h.Write(salt)
	h.Write(h2[:])
	h3 := h.Sum(nil)
	for i := range h3 {
		h3[i] ^= h1[i]
	}
	return h3
}

func (c *conn) handshake() error {
	salt := scramble()
	b := []byte{10}
	b = append(b, sql.ServerVersion...)
	b = append(b, 0)
	b = binary.LittleEndian.AppendUint32(b, c.sess.ID)
	b = append(b, salt[:8]...)
	b = append(b, 0)
	b = binary.LittleEndian.AppendUint16(b, uint16(serverCaps&0xffff))
	b = append(b, charsetUTF8MB4)
	b = binary.LittleEndian.AppendUint16(b, statusAutocommit)
	b = binary.LittleEndian.AppendUint16(b, uint16(serverCaps>>16))
	b = append(b, 21)
	b = append(b, make([]byte, 10)...)
	b = append(b, salt[8:]...)
	b = append(b, 0)
	b = append(b, "mysql_native_password"...)
	b = append(b, 0)
	c.p.seq = 0
	if err := c.p.writePacket(b); err != nil {
		return err
	}
	if err := c.p.flush(); err != nil {
		return err
	}
	_ = c.nc.SetReadDeadline(time.Now().Add(30 * time.Second))
	defer c.nc.SetReadDeadline(time.Time{})
	pkt, err := c.p.readPacket()
	if err != nil {
		return err
	}
	r := &reader{b: pkt}
	caps := r.uint32()
	if caps&clientProtocol41 == 0 {
		c.writeErr(1251, "08004", "Client does not support authentication protocol requested by server; consider upgrading MySQL client")
		c.p.flush()
		return errors.New("old protocol")
	}
	if caps&clientSSL != 0 && r.left() <= 32 {
		c.writeErr(1045, "28000", "DuoDB does not support SSL; connect without SSL (for mysql2/oxmysql leave ssl off)")
		c.p.flush()
		return errors.New("ssl requested")
	}
	c.caps = caps & serverCaps
	r.uint32() // max packet
	r.byte1()  // charset
	r.bytes(23)
	user := r.nulString()
	var auth []byte
	switch {
	case caps&clientPluginAuthLenEnc != 0:
		auth = r.lenEncBytes()
	case caps&clientSecureConn != 0:
		auth = r.bytes(int(r.byte1()))
	default:
		auth = []byte(r.nulString())
	}
	dbName := ""
	if caps&clientConnectWithDB != 0 && r.left() > 0 {
		dbName = r.nulString()
	}
	plugin := "mysql_native_password"
	if caps&clientPluginAuth != 0 && r.left() > 0 {
		plugin = r.nulString()
	}
	if plugin != "mysql_native_password" && plugin != "" {
		// Ask the client to switch to mysql_native_password.
		sw := []byte{0xfe}
		sw = append(sw, "mysql_native_password"...)
		sw = append(sw, 0)
		sw = append(sw, salt...)
		sw = append(sw, 0)
		if err := c.p.writePacket(sw); err != nil {
			return err
		}
		if err := c.p.flush(); err != nil {
			return err
		}
		if auth, err = c.p.readPacket(); err != nil {
			return err
		}
	}
	if !c.checkAuth(user, auth, salt) {
		used := "NO"
		if len(auth) > 0 {
			used = "YES"
		}
		c.writeErr(1045, "28000", fmt.Sprintf("Access denied for user '%s'@'%s' (using password: %s)", user, c.sess.Host, used))
		c.p.flush()
		return errors.New("access denied")
	}
	c.sess.User = user
	c.sess.DB = dbName
	c.writeOK(0, 0, 0, "")
	return c.p.flush()
}

func (c *conn) checkAuth(user string, auth, salt []byte) bool {
	cfg := c.srv.cfg
	if cfg.Password == "" {
		return true
	}
	if cfg.User != "" && user != cfg.User {
		return false
	}
	want := nativePassword(salt, cfg.Password)
	return len(auth) == len(want) && subtle.ConstantTimeCompare(auth, want) == 1
}

// ---- responses ---------------------------------------------------------------------------

func (c *conn) status() uint16 {
	st := uint16(statusAutocommit)
	if c.sess.InTransaction() {
		st |= statusInTrans
	}
	return st
}

func (c *conn) writeOK(affected, insertID uint64, flags uint16, info string) error {
	b := []byte{0}
	b = appendLenEncInt(b, affected)
	b = appendLenEncInt(b, insertID)
	b = binary.LittleEndian.AppendUint16(b, c.status()|flags)
	b = binary.LittleEndian.AppendUint16(b, 0)
	b = append(b, info...)
	return c.p.writePacket(b)
}

func (c *conn) writeEOF(flags uint16) error {
	b := []byte{0xfe, 0, 0}
	b = binary.LittleEndian.AppendUint16(b, c.status()|flags)
	return c.p.writePacket(b)
}

func (c *conn) writeErr(code uint16, state, msg string) error {
	b := []byte{0xff}
	b = binary.LittleEndian.AppendUint16(b, code)
	b = append(b, '#')
	b = append(b, state...)
	b = append(b, msg...)
	return c.p.writePacket(b)
}

func (c *conn) writeError(err error) error {
	code, state, msg := sql.ErrorCode(err)
	return c.writeErr(code, state, msg)
}

// ---- commands ----------------------------------------------------------------------------

const (
	comQuit             = 0x01
	comInitDB           = 0x02
	comQuery            = 0x03
	comFieldList        = 0x04
	comStatistics       = 0x09
	comProcessKill      = 0x0c
	comDebug            = 0x0d
	comPing             = 0x0e
	comStmtPrepare      = 0x16
	comStmtExecute      = 0x17
	comStmtSendLongData = 0x18
	comStmtClose        = 0x19
	comStmtReset        = 0x1a
	comSetOption        = 0x1b
	comStmtFetch        = 0x1c
	comResetConnection  = 0x1f
)

func (c *conn) dispatch(pkt []byte) (bool, error) {
	cmd, data := pkt[0], pkt[1:]
	switch cmd {
	case comQuit:
		return true, nil
	case comPing, comDebug, comProcessKill:
		return false, c.writeOK(0, 0, 0, "")
	case comInitDB:
		c.sess.DB = string(data)
		return false, c.writeOK(0, 0, 0, "")
	case comQuery:
		return false, c.query(string(data))
	case comFieldList:
		return false, c.writeEOF(0)
	case comStatistics:
		return false, c.p.writePacket([]byte("Uptime: 1  Threads: 1  Questions: 0  Slow queries: 0  Opens: 0  Flush tables: 0  Open tables: 0  Queries per second avg: 0.000"))
	case comSetOption:
		if len(data) >= 2 {
			if binary.LittleEndian.Uint16(data) == 0 {
				c.caps |= clientMultiStatements
			} else {
				c.caps &^= clientMultiStatements
			}
		}
		return false, c.writeEOF(0)
	case comResetConnection:
		c.sess.Reset()
		c.stmts = map[uint32]*stmt{}
		return false, c.writeOK(0, 0, 0, "")
	case comStmtPrepare:
		return false, c.prepare(string(data))
	case comStmtExecute:
		return false, c.execute(data)
	case comStmtSendLongData:
		if len(data) >= 6 {
			id := binary.LittleEndian.Uint32(data)
			param := int(binary.LittleEndian.Uint16(data[4:]))
			if st := c.stmts[id]; st != nil {
				if st.longData == nil {
					st.longData = map[int][]byte{}
				}
				st.longData[param] = append(st.longData[param], data[6:]...)
			}
		}
		return false, nil // no response
	case comStmtClose:
		if len(data) >= 4 {
			delete(c.stmts, binary.LittleEndian.Uint32(data))
		}
		return false, nil // no response
	case comStmtReset:
		if len(data) >= 4 {
			if st := c.stmts[binary.LittleEndian.Uint32(data)]; st != nil {
				st.longData = nil
			}
		}
		return false, c.writeOK(0, 0, 0, "")
	case comStmtFetch:
		return false, c.writeErr(1243, "HY000", "Cursors are not supported by DuoDB")
	}
	return false, c.writeErr(1047, "08S01", "Unknown command")
}

func (c *conn) query(q string) error {
	c.srv.log.Debug("mysql query", "conn", c.sess.ID, "sql", q)
	p, err := sql.Prepare(q)
	if err != nil {
		return c.writeError(err)
	}
	if len(p.Stmts) > 1 && c.caps&clientMultiStatements == 0 {
		return c.writeErr(1064, "42000", "You have an error in your SQL syntax: multiple statements are not allowed on this connection (enable multipleStatements in your driver)")
	}
	if p.Params > 0 {
		return c.writeErr(1064, "42000", "You have an error in your SQL syntax: '?' placeholders need a prepared statement")
	}
	results, err := c.sess.ExecPrepared(p, nil)
	return c.sendResults(results, err, false)
}

// sendResults writes each result, chained with SERVER_MORE_RESULTS_EXISTS,
// and the error that stopped the statements, if any.
func (c *conn) sendResults(results []*sql.Result, err error, binary bool) error {
	for i, res := range results {
		more := uint16(0)
		if i < len(results)-1 || err != nil {
			more = statusMoreResults
		}
		if werr := c.sendResult(res, more, binary); werr != nil {
			return werr
		}
	}
	if err != nil {
		return c.writeError(err)
	}
	return nil
}

func (c *conn) sendResult(res *sql.Result, more uint16, bin bool) error {
	if !res.IsQuery() {
		affected := res.Affected
		if c.caps&clientFoundRows != 0 && res.Matched > affected {
			affected = res.Matched
		}
		return c.writeOK(affected, res.InsertID, more, res.Info)
	}
	if len(res.Columns) == 0 {
		return c.writeOK(0, 0, more, "")
	}
	if err := c.p.writePacket(appendLenEncInt(nil, uint64(len(res.Columns)))); err != nil {
		return err
	}
	for i := range res.Columns {
		if err := c.p.writePacket(columnDef(&res.Columns[i], c.sess.DB)); err != nil {
			return err
		}
	}
	if err := c.writeEOF(0); err != nil {
		return err
	}
	var buf []byte
	for _, row := range res.Rows {
		buf = buf[:0]
		if bin {
			buf = binaryRow(buf, row, res.Columns)
		} else {
			for i, v := range row {
				if v == nil {
					buf = append(buf, 0xfb)
					continue
				}
				buf = appendLenEncBytes(buf, textValue(v, &res.Columns[i]))
			}
		}
		if err := c.p.writePacket(buf); err != nil {
			return err
		}
	}
	return c.writeEOF(more)
}

// ---- prepared statements --------------------------------------------------------------------

func (c *conn) prepare(q string) error {
	c.srv.log.Debug("mysql prepare", "conn", c.sess.ID, "sql", q)
	p, err := sql.Prepare(q)
	if err != nil {
		return c.writeError(err)
	}
	c.nextStm++
	st := &stmt{id: c.nextStm, prep: p}
	c.stmts[st.id] = st
	b := []byte{0}
	b = binary.LittleEndian.AppendUint32(b, st.id)
	b = binary.LittleEndian.AppendUint16(b, 0) // columns: sent with each execute
	b = binary.LittleEndian.AppendUint16(b, uint16(p.Params))
	b = append(b, 0, 0, 0)
	if err := c.p.writePacket(b); err != nil {
		return err
	}
	if p.Params > 0 {
		for i := 0; i < p.Params; i++ {
			ci := sql.ColumnInfo{Name: "?", Type: "VARCHAR"}
			if err := c.p.writePacket(columnDef(&ci, "")); err != nil {
				return err
			}
		}
		return c.writeEOF(0)
	}
	return nil
}

func (c *conn) execute(data []byte) error {
	r := &reader{b: data}
	id := r.uint32()
	st := c.stmts[id]
	if st == nil {
		return c.writeErr(1243, "HY000", fmt.Sprintf("Unknown prepared statement handler (%d) given to mysqld_stmt_execute", id))
	}
	r.byte1()  // flags
	r.uint32() // iteration count
	n := st.prep.Params
	args := make([]sql.Value, n)
	if n > 0 {
		nullMap := r.bytes((n + 7) / 8)
		if r.byte1() == 1 {
			st.types = make([]uint16, n)
			for i := 0; i < n; i++ {
				st.types[i] = r.uint16()
			}
		}
		if len(st.types) != n {
			return c.writeErr(1210, "HY000", "Incorrect arguments to mysqld_stmt_execute: parameter types were never sent")
		}
		for i := 0; i < n; i++ {
			if ld, has := st.longData[i]; has {
				args[i] = string(ld)
				continue
			}
			if nullMap != nil && nullMap[i/8]&(1<<(i%8)) != 0 {
				continue
			}
			args[i] = readParam(r, st.types[i])
		}
		if r.err {
			return c.writeErr(1210, "HY000", "Incorrect arguments to mysqld_stmt_execute: malformed parameters")
		}
	}
	st.longData = nil
	c.srv.log.Debug("mysql execute", "conn", c.sess.ID, "sql", st.prep.SQL, "args", args)
	results, err := c.sess.ExecPrepared(st.prep, args)
	return c.sendResults(results, err, true)
}

// MySQL field types.
const (
	tDecimal    = 0
	tTiny       = 1
	tShort      = 2
	tLong       = 3
	tFloat      = 4
	tDouble     = 5
	tNull       = 6
	tTimestamp  = 7
	tLongLong   = 8
	tInt24      = 9
	tDate       = 10
	tTime       = 11
	tDateTime   = 12
	tYear       = 13
	tVarchar    = 15
	tBit        = 16
	tJSON       = 245
	tNewDecimal = 246
	tEnum       = 247
	tSet        = 248
	tTinyBlob   = 249
	tMediumBlob = 250
	tLongBlob   = 251
	tBlob       = 252
	tVarString  = 253
	tString     = 254
	tGeometry   = 255
)

func readParam(r *reader, typ uint16) sql.Value {
	unsigned := typ&0x8000 != 0
	switch byte(typ) {
	case tNull:
		return nil
	case tTiny:
		v := r.byte1()
		if unsigned {
			return int64(v)
		}
		return int64(int8(v))
	case tShort, tYear:
		v := r.uint16()
		if unsigned {
			return int64(v)
		}
		return int64(int16(v))
	case tLong, tInt24:
		v := r.uint32()
		if unsigned {
			return int64(v)
		}
		return int64(int32(v))
	case tLongLong:
		v := r.uint64()
		if unsigned && v > math.MaxInt64 {
			return v
		}
		if unsigned {
			return int64(v)
		}
		return int64(v)
	case tFloat:
		return float64(math.Float32frombits(r.uint32()))
	case tDouble:
		return math.Float64frombits(r.uint64())
	case tDate, tDateTime, tTimestamp:
		n := int(r.byte1())
		b := r.bytes(n)
		if n == 0 || b == nil {
			return "0000-00-00 00:00:00"
		}
		y := int(binary.LittleEndian.Uint16(b))
		s := fmt.Sprintf("%04d-%02d-%02d", y, b[2], b[3])
		if byte(typ) == tDate && n == 4 {
			return s
		}
		var h, m, sec byte
		if n >= 7 {
			h, m, sec = b[4], b[5], b[6]
		}
		s += fmt.Sprintf(" %02d:%02d:%02d", h, m, sec)
		if n >= 11 {
			if us := binary.LittleEndian.Uint32(b[7:]); us > 0 {
				s += fmt.Sprintf(".%06d", us)
			}
		}
		return s
	case tTime:
		n := int(r.byte1())
		b := r.bytes(n)
		if n == 0 || b == nil {
			return "00:00:00"
		}
		neg := b[0] == 1
		days := binary.LittleEndian.Uint32(b[1:])
		h := uint32(b[5]) + days*24
		s := fmt.Sprintf("%02d:%02d:%02d", h, b[6], b[7])
		if neg {
			s = "-" + s
		}
		return s
	case tDecimal, tNewDecimal:
		b := r.lenEncBytes()
		return sql.Dec(string(b))
	case tTinyBlob, tMediumBlob, tLongBlob, tBlob, tGeometry:
		b := r.lenEncBytes()
		return string(b)
	default: // strings, JSON, ENUM, SET, BIT
		b := r.lenEncBytes()
		return string(b)
	}
}

// ---- column definitions and values --------------------------------------------------------------

func fieldType(ci *sql.ColumnInfo) (typ byte, charset uint16, length uint32, flags uint16, decimals byte) {
	charset = charsetBinary
	textLen := func(n int) uint32 {
		if n <= 0 {
			n = 255
		}
		return uint32(n * 4)
	}
	switch ci.Type {
	case "TINYINT", "BOOLEAN":
		typ, length = tTiny, 4
		if ci.Len > 0 {
			length = uint32(ci.Len)
		}
	case "SMALLINT":
		typ, length = tShort, 6
	case "MEDIUMINT":
		typ, length = tInt24, 9
	case "INT", "INTEGER":
		typ, length = tLong, 11
	case "BIGINT":
		typ, length = tLongLong, 20
	case "YEAR":
		typ, length = tYear, 4
	case "BIT":
		typ, length = tBit, uint32(max(ci.Len, 1))
	case "FLOAT":
		typ, length, decimals = tFloat, 12, 31
	case "DOUBLE", "REAL":
		typ, length, decimals = tDouble, 22, 31
	case "DECIMAL", "NUMERIC":
		typ, length, decimals = tNewDecimal, uint32(max(ci.Len, 1)+2), byte(ci.Scale)
	case "DATE":
		typ, length = tDate, 10
	case "DATETIME":
		typ, length = tDateTime, 19
	case "TIMESTAMP":
		typ, length = tTimestamp, 19
		flags |= 1024
	case "TIME":
		typ, length = tTime, 10
	case "JSON":
		typ, length = tJSON, 1<<32-1
	case "BINARY":
		typ, length = tString, uint32(max(ci.Len, 1))
		flags |= 128
	case "VARBINARY":
		typ, length = tVarString, uint32(max(ci.Len, 1))
		flags |= 128
	case "TINYBLOB", "BLOB", "MEDIUMBLOB", "LONGBLOB":
		typ, length = tBlob, 1<<32-1
		flags |= 16 | 128
	case "TINYTEXT", "TEXT", "MEDIUMTEXT", "LONGTEXT":
		typ, charset, length = tBlob, charsetUTF8MB4, 1<<32-1
		flags |= 16
	case "CHAR":
		typ, charset, length = tString, charsetUTF8MB4, textLen(ci.Len)
	case "ENUM":
		typ, charset, length = tString, charsetUTF8MB4, textLen(ci.Len)
		flags |= 256
	case "SET":
		typ, charset, length = tString, charsetUTF8MB4, textLen(ci.Len)
		flags |= 2048
	case "NULL":
		typ, length = tNull, 0
	default: // VARCHAR and unknown
		typ, charset, length = tVarString, charsetUTF8MB4, textLen(ci.Len)
	}
	if ci.NotNull {
		flags |= 1
	}
	if ci.PK {
		flags |= 2
	}
	if ci.Unique {
		flags |= 4
	}
	if ci.Unsigned {
		flags |= 32
	}
	if ci.AutoInc {
		flags |= 512
	}
	switch typ {
	case tTiny, tShort, tLong, tInt24, tLongLong, tYear, tFloat, tDouble, tNewDecimal:
		flags |= 32768
	}
	return
}

func columnDef(ci *sql.ColumnInfo, schema string) []byte {
	typ, charset, length, flags, decimals := fieldType(ci)
	b := appendLenEncString(nil, "def")
	if ci.OrgTable != "" {
		b = appendLenEncString(b, schema)
	} else {
		b = appendLenEncString(b, "")
	}
	b = appendLenEncString(b, ci.Table)
	b = appendLenEncString(b, ci.OrgTable)
	b = appendLenEncString(b, ci.Name)
	org := ci.OrgName
	if org == "" && ci.OrgTable != "" {
		org = ci.Name
	}
	b = appendLenEncString(b, org)
	b = append(b, 0x0c)
	b = binary.LittleEndian.AppendUint16(b, charset)
	b = binary.LittleEndian.AppendUint32(b, length)
	b = append(b, typ)
	b = binary.LittleEndian.AppendUint16(b, flags)
	b = append(b, decimals, 0, 0)
	return b
}

func textValue(v sql.Value, ci *sql.ColumnInfo) []byte {
	switch x := v.(type) {
	case []byte:
		return x
	case string:
		return []byte(x)
	case int64:
		return strconv.AppendInt(nil, x, 10)
	case uint64:
		return strconv.AppendUint(nil, x, 10)
	case float64:
		if ci.Type == "FLOAT" {
			return strconv.AppendFloat(nil, x, 'g', -1, 32)
		}
		return strconv.AppendFloat(nil, x, 'g', -1, 64)
	case sql.Dec:
		return []byte(x)
	}
	return []byte(fmt.Sprint(v))
}

func toInt64(v sql.Value) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case uint64:
		return int64(x)
	case float64:
		return int64(math.Round(x))
	case sql.Dec:
		f, _ := strconv.ParseFloat(string(x), 64)
		return int64(math.Round(f))
	case string:
		s := strings.TrimSpace(x)
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
		if n, err := strconv.ParseUint(s, 10, 64); err == nil {
			return int64(n)
		}
		f, _ := strconv.ParseFloat(s, 64)
		return int64(math.Round(f))
	case []byte:
		return toInt64(string(x))
	}
	return 0
}

func toFloat64(v sql.Value) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int64:
		return float64(x)
	case uint64:
		return float64(x)
	}
	f, _ := strconv.ParseFloat(strings.TrimSpace(string(textValue(v, &sql.ColumnInfo{}))), 64)
	return f
}

// appendDateTime encodes "YYYY-MM-DD[ HH:MM:SS[.ffffff]]" in binary form.
func appendDateTime(b []byte, s string) []byte {
	var y, mo, d, h, mi, sec, us int
	n, _ := fmt.Sscanf(s, "%d-%d-%d %d:%d:%d", &y, &mo, &d, &h, &mi, &sec)
	if i := strings.IndexByte(s, '.'); i >= 0 && n >= 6 {
		frac := s[i+1:]
		for len(frac) < 6 {
			frac += "0"
		}
		us, _ = strconv.Atoi(frac[:6])
	}
	switch {
	case n < 3 || (y == 0 && mo == 0 && d == 0 && h == 0 && mi == 0 && sec == 0 && us == 0):
		return append(b, 0)
	case us != 0:
		b = append(b, 11)
	case h == 0 && mi == 0 && sec == 0:
		b = append(b, 4)
		b = binary.LittleEndian.AppendUint16(b, uint16(y))
		return append(b, byte(mo), byte(d))
	default:
		b = append(b, 7)
	}
	b = binary.LittleEndian.AppendUint16(b, uint16(y))
	b = append(b, byte(mo), byte(d), byte(h), byte(mi), byte(sec))
	if us != 0 {
		b = binary.LittleEndian.AppendUint32(b, uint32(us))
	}
	return b
}

func appendTime(b []byte, s string) []byte {
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var h, m, sec int
	if n, _ := fmt.Sscanf(s, "%d:%d:%d", &h, &m, &sec); n < 2 {
		return append(b, 0)
	}
	if h == 0 && m == 0 && sec == 0 {
		return append(b, 0)
	}
	b = append(b, 8)
	if neg {
		b = append(b, 1)
	} else {
		b = append(b, 0)
	}
	b = binary.LittleEndian.AppendUint32(b, uint32(h/24))
	return append(b, byte(h%24), byte(m), byte(sec))
}

func binaryRow(b []byte, row []sql.Value, cols []sql.ColumnInfo) []byte {
	b = append(b, 0)
	nullLen := (len(cols) + 7 + 2) / 8
	start := len(b)
	b = append(b, make([]byte, nullLen)...)
	for i, v := range row {
		if v == nil {
			pos := i + 2
			b[start+pos/8] |= 1 << (pos % 8)
			continue
		}
		typ, _, _, _, _ := fieldType(&cols[i])
		switch typ {
		case tTiny:
			b = append(b, byte(toInt64(v)))
		case tShort, tYear:
			b = binary.LittleEndian.AppendUint16(b, uint16(toInt64(v)))
		case tLong, tInt24:
			b = binary.LittleEndian.AppendUint32(b, uint32(toInt64(v)))
		case tLongLong:
			if u, isU := v.(uint64); isU {
				b = binary.LittleEndian.AppendUint64(b, u)
			} else {
				b = binary.LittleEndian.AppendUint64(b, uint64(toInt64(v)))
			}
		case tFloat:
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(float32(toFloat64(v))))
		case tDouble:
			b = binary.LittleEndian.AppendUint64(b, math.Float64bits(toFloat64(v)))
		case tDate, tDateTime, tTimestamp:
			b = appendDateTime(b, string(textValue(v, &cols[i])))
		case tTime:
			b = appendTime(b, string(textValue(v, &cols[i])))
		case tNull:
			pos := i + 2
			b[start+pos/8] |= 1 << (pos % 8)
		default:
			b = appendLenEncBytes(b, textValue(v, &cols[i]))
		}
	}
	return b
}
