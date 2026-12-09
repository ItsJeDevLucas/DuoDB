package sql

import (
	"fmt"
	"strconv"
	"strings"
)

type parser struct {
	src    string
	toks   []token
	i      int
	params int
}

// Parse parses one or more statements separated by semicolons. It also
// returns how many ? placeholders the text has.
func Parse(src string) ([]Stmt, int, error) {
	toks, err := lex(src)
	if err != nil {
		return nil, 0, err
	}
	p := &parser{src: src, toks: toks}
	var out []Stmt
	for {
		for p.op(";") {
		}
		if p.peek().kind == tEOF {
			break
		}
		s, err := p.statement()
		if err != nil {
			return nil, 0, err
		}
		out = append(out, s)
		if !p.op(";") && p.peek().kind != tEOF {
			return nil, 0, p.errf("unexpected text")
		}
	}
	if len(out) == 0 {
		return nil, 0, &SyntaxError{Msg: "Query was empty"}
	}
	return out, p.params, nil
}

// token helpers

func (p *parser) peek() token { return p.toks[p.i] }
func (p *parser) peekAt(n int) token {
	if p.i+n < len(p.toks) {
		return p.toks[p.i+n]
	}
	return p.toks[len(p.toks)-1]
}
func (p *parser) next() token {
	t := p.toks[p.i]
	if t.kind != tEOF {
		p.i++
	}
	return t
}

func (p *parser) errf(format string, a ...any) error {
	t := p.peek()
	if t.kind == tEOF {
		return &SyntaxError{Msg: fmt.Sprintf(format, a...)}
	}
	return &SyntaxError{Msg: fmt.Sprintf(format, a...), Near: near(p.src, t.pos)}
}

// kw consumes the keyword if it is next.
func (p *parser) kw(words ...string) bool {
	for n, w := range words {
		if !p.peekAt(n).is(w) {
			return false
		}
	}
	p.i += len(words)
	return true
}

func (p *parser) expectKw(words ...string) error {
	if !p.kw(words...) {
		return p.errf("expected %s", strings.Join(words, " "))
	}
	return nil
}

func (p *parser) op(o string) bool {
	if t := p.peek(); t.kind == tOp && t.text == o {
		p.i++
		return true
	}
	return false
}

func (p *parser) expectOp(o string) error {
	if !p.op(o) {
		return p.errf("expected '%s'", o)
	}
	return nil
}

var reserved = map[string]bool{
	"SELECT": true, "FROM": true, "WHERE": true, "GROUP": true, "ORDER": true, "BY": true, "LIMIT": true,
	"HAVING": true, "JOIN": true, "INNER": true, "LEFT": true, "RIGHT": true, "CROSS": true, "ON": true,
	"USING": true, "AND": true, "OR": true, "NOT": true, "AS": true, "SET": true, "VALUES": true, "INTO": true,
	"UNION": true, "OFFSET": true, "FOR": true, "OUTER": true, "NATURAL": true, "STRAIGHT_JOIN": true,
	"WHEN": true, "THEN": true, "ELSE": true, "END": true, "IN": true, "IS": true, "LIKE": true, "BETWEEN": true,
	"DUPLICATE": true, "LOCK": true, "WINDOW": true, "INTERVAL": false,
}

// ident reads a table or column name.
func (p *parser) ident() (string, error) {
	t := p.peek()
	switch t.kind {
	case tQuoted:
		p.i++
		return t.text, nil
	case tIdent:
		if reserved[strings.ToUpper(t.text)] {
			return "", p.errf("unexpected keyword %s", t.text)
		}
		p.i++
		return t.text, nil
	case tString: // 'name' is allowed for aliases
		p.i++
		return t.text, nil
	}
	return "", p.errf("expected a name")
}

// tableName reads name or db.name and returns the table part.
func (p *parser) tableName() (string, error) {
	n, err := p.ident()
	if err != nil {
		return "", err
	}
	if p.peek().kind == tOp && p.peek().text == "." {
		p.i++
		t, err := p.ident()
		switch strings.ToLower(n) {
		case "information_schema", "mysql", "performance_schema", "sys":
			return strings.ToLower(n) + "." + t, err // system tables keep their schema
		}
		return t, err
	}
	return n, nil
}

func (p *parser) identList() ([]string, error) {
	if err := p.expectOp("("); err != nil {
		return nil, err
	}
	var out []string
	for {
		n, err := p.ident()
		if err != nil {
			return nil, err
		}
		// index prefix length: KEY (name(10))
		if p.op("(") {
			p.next()
			if err := p.expectOp(")"); err != nil {
				return nil, err
			}
		}
		p.kw("ASC")
		p.kw("DESC")
		out = append(out, n)
		if !p.op(",") {
			break
		}
	}
	return out, p.expectOp(")")
}

// skipParens skips a balanced ( ... ) group, if one is next.
func (p *parser) skipParens() {
	if !p.op("(") {
		return
	}
	depth := 1
	for depth > 0 && p.peek().kind != tEOF {
		t := p.next()
		if t.kind == tOp && t.text == "(" {
			depth++
		}
		if t.kind == tOp && t.text == ")" {
			depth--
		}
	}
}

// skipToEnd skips the rest of the statement.
func (p *parser) skipToEnd() {
	for {
		t := p.peek()
		if t.kind == tEOF || (t.kind == tOp && t.text == ";") {
			return
		}
		p.i++
	}
}

// statements

func (p *parser) statement() (Stmt, error) {
	t := p.peek()
	if t.kind == tOp && t.text == "(" {
		return p.selectStmt()
	}
	if t.kind != tIdent {
		return nil, p.errf("expected a statement")
	}
	switch strings.ToUpper(t.text) {
	case "SELECT", "WITH":
		return p.selectStmt()
	case "INSERT", "REPLACE":
		return p.insert()
	case "UPDATE":
		return p.update()
	case "DELETE":
		return p.delete()
	case "CREATE":
		return p.create()
	case "DROP":
		return p.drop()
	case "TRUNCATE":
		p.next()
		p.kw("TABLE")
		n, err := p.tableName()
		return &Truncate{Table: n}, err
	case "ALTER":
		return p.alter()
	case "SHOW":
		return p.show()
	case "DESCRIBE", "DESC", "EXPLAIN":
		p.next()
		if p.peek().is("SELECT") {
			p.skipToEnd()
			return &Noop{What: "EXPLAIN"}, nil
		}
		n, err := p.tableName()
		if err != nil {
			return nil, err
		}
		p.skipToEnd()
		return &Show{What: "COLUMNS", Table: n}, nil
	case "SET":
		return p.set()
	case "USE":
		p.next()
		n, err := p.ident()
		return &Use{DB: n}, err
	case "BEGIN":
		p.next()
		p.kw("WORK")
		return &TxStmt{Kind: "BEGIN"}, nil
	case "START":
		p.next()
		if err := p.expectKw("TRANSACTION"); err != nil {
			return nil, err
		}
		p.skipToEnd()
		return &TxStmt{Kind: "BEGIN"}, nil
	case "COMMIT":
		p.next()
		p.skipToEnd()
		return &TxStmt{Kind: "COMMIT"}, nil
	case "ROLLBACK":
		p.next()
		if p.peek().is("TO") {
			return nil, p.errf("savepoints are not supported")
		}
		p.skipToEnd()
		return &TxStmt{Kind: "ROLLBACK"}, nil
	case "LOCK", "UNLOCK", "ANALYZE", "OPTIMIZE", "CHECK", "REPAIR", "FLUSH", "SAVEPOINT", "RELEASE", "KILL", "GRANT", "REVOKE", "DO":
		p.skipToEnd()
		return &Noop{What: strings.ToUpper(t.text)}, nil
	}
	return nil, p.errf("unsupported statement")
}

func (p *parser) selectStmt() (Stmt, error) {
	s, err := p.selectExpr()
	if err != nil {
		return nil, err
	}
	return s, nil
}

// selectExpr parses SELECT ... [UNION ...], also in parentheses.
func (p *parser) selectExpr() (*Select, error) {
	var s *Select
	var err error
	if p.op("(") {
		s, err = p.selectExpr()
		if err != nil {
			return nil, err
		}
		if err := p.expectOp(")"); err != nil {
			return nil, err
		}
	} else {
		s, err = p.selectCore()
		if err != nil {
			return nil, err
		}
	}
	if p.kw("UNION") {
		all := p.kw("ALL")
		p.kw("DISTINCT")
		next, err := p.selectExpr()
		if err != nil {
			return nil, err
		}
		last := s
		for last.Union != nil {
			last = last.Union
		}
		last.Union, last.UnionAll = next, all
	}
	return s, nil
}

func (p *parser) selectCore() (*Select, error) {
	if p.peek().is("WITH") {
		return nil, p.errf("WITH is not supported")
	}
	if err := p.expectKw("SELECT"); err != nil {
		return nil, err
	}
	s := &Select{}
	for {
		switch {
		case p.kw("DISTINCT"), p.kw("DISTINCTROW"):
			s.Distinct = true
			continue
		case p.kw("ALL"), p.kw("SQL_CALC_FOUND_ROWS"), p.kw("SQL_NO_CACHE"), p.kw("SQL_CACHE"), p.kw("HIGH_PRIORITY"), p.kw("STRAIGHT_JOIN"):
			continue
		}
		break
	}
	for {
		item, err := p.selectItem()
		if err != nil {
			return nil, err
		}
		s.Items = append(s.Items, item)
		if !p.op(",") {
			break
		}
	}
	if p.kw("FROM") {
		if p.kw("DUAL") {
			// SELECT 1 FROM DUAL
		} else {
			from, err := p.fromClause()
			if err != nil {
				return nil, err
			}
			s.From = from
		}
	}
	var err error
	if p.kw("WHERE") {
		if s.Where, err = p.expr(); err != nil {
			return nil, err
		}
	}
	if p.kw("GROUP", "BY") {
		for {
			e, err := p.expr()
			if err != nil {
				return nil, err
			}
			p.kw("ASC")
			p.kw("DESC")
			s.GroupBy = append(s.GroupBy, e)
			if !p.op(",") {
				break
			}
		}
		p.kw("WITH", "ROLLUP")
	}
	if p.kw("HAVING") {
		if s.Having, err = p.expr(); err != nil {
			return nil, err
		}
	}
	if s.OrderBy, err = p.orderBy(); err != nil {
		return nil, err
	}
	if s.Limit, s.Offset, err = p.limit(); err != nil {
		return nil, err
	}
	if p.kw("FOR", "UPDATE") || p.kw("LOCK", "IN", "SHARE", "MODE") || p.kw("FOR", "SHARE") {
		p.kw("NOWAIT")
		p.kw("SKIP", "LOCKED")
	}
	return s, nil
}

func (p *parser) selectItem() (SelectItem, error) {
	start := p.peek().pos
	if p.op("*") {
		return SelectItem{Star: true}, nil
	}
	// t.*
	if (p.peek().kind == tIdent || p.peek().kind == tQuoted) && p.peekAt(1).kind == tOp && p.peekAt(1).text == "." &&
		p.peekAt(2).kind == tOp && p.peekAt(2).text == "*" {
		t := p.next().text
		p.next()
		p.next()
		return SelectItem{Star: true, StarTable: t}, nil
	}
	e, err := p.expr()
	if err != nil {
		return SelectItem{}, err
	}
	end := p.peek().pos
	if p.peek().kind == tEOF {
		end = len(p.src)
	}
	item := SelectItem{Expr: e, Text: strings.TrimSpace(p.src[start:end])}
	if c, ok := e.(*Col); ok {
		item.Text = c.Name
	}
	if p.kw("AS") {
		a, err := p.ident()
		if err != nil {
			return item, err
		}
		item.Alias = a
	} else if t := p.peek(); t.kind == tQuoted || t.kind == tString || (t.kind == tIdent && !reserved[strings.ToUpper(t.text)]) {
		item.Alias, _ = p.ident()
	}
	return item, nil
}

func (p *parser) fromClause() ([]TableRef, error) {
	var refs []TableRef
	first, err := p.tableRef()
	if err != nil {
		return nil, err
	}
	refs = append(refs, first)
	for {
		join := ""
		switch {
		case p.op(","):
			join = "CROSS"
		case p.kw("JOIN"), p.kw("INNER", "JOIN"), p.kw("STRAIGHT_JOIN"):
			join = "INNER"
		case p.kw("CROSS", "JOIN"):
			join = "CROSS"
		case p.kw("LEFT", "JOIN"), p.kw("LEFT", "OUTER", "JOIN"):
			join = "LEFT"
		case p.kw("RIGHT", "JOIN"), p.kw("RIGHT", "OUTER", "JOIN"):
			join = "RIGHT"
		default:
			return refs, nil
		}
		r, err := p.tableRef()
		if err != nil {
			return nil, err
		}
		r.Join = join
		if p.kw("ON") {
			if r.On, err = p.expr(); err != nil {
				return nil, err
			}
		} else if p.kw("USING") {
			if r.Using, err = p.identList(); err != nil {
				return nil, err
			}
		}
		refs = append(refs, r)
	}
}

func (p *parser) tableRef() (TableRef, error) {
	var r TableRef
	if p.op("(") {
		sub, err := p.selectExpr()
		if err != nil {
			return r, err
		}
		if err := p.expectOp(")"); err != nil {
			return r, err
		}
		r.Sub = sub
	} else {
		n, err := p.tableName()
		if err != nil {
			return r, err
		}
		r.Name = n
	}
	if p.kw("AS") {
		a, err := p.ident()
		if err != nil {
			return r, err
		}
		r.Alias = a
	} else if t := p.peek(); t.kind == tQuoted || (t.kind == tIdent && !reserved[strings.ToUpper(t.text)] && !t.is("USE") && !t.is("FORCE") && !t.is("IGNORE")) {
		r.Alias, _ = p.ident()
	}
	// index hints: USE INDEX (...), FORCE INDEX (...)
	for p.kw("USE") || p.kw("FORCE") || p.kw("IGNORE") {
		p.kw("INDEX")
		p.kw("KEY")
		if p.kw("FOR") {
			p.next()
			p.kw("BY")
		}
		p.skipParens()
	}
	if r.Sub != nil && r.Alias == "" {
		return r, p.errf("every derived table must have its own alias")
	}
	return r, nil
}

func (p *parser) orderBy() ([]OrderItem, error) {
	if !p.kw("ORDER", "BY") {
		return nil, nil
	}
	var out []OrderItem
	for {
		e, err := p.expr()
		if err != nil {
			return nil, err
		}
		it := OrderItem{Expr: e}
		if p.kw("DESC") {
			it.Desc = true
		} else {
			p.kw("ASC")
		}
		out = append(out, it)
		if !p.op(",") {
			return out, nil
		}
	}
}

func (p *parser) limit() (Expr, Expr, error) {
	if !p.kw("LIMIT") {
		return nil, nil, nil
	}
	a, err := p.primary()
	if err != nil {
		return nil, nil, err
	}
	if p.op(",") {
		b, err := p.primary()
		return b, a, err
	}
	if p.kw("OFFSET") {
		b, err := p.primary()
		return a, b, err
	}
	return a, nil, nil
}

func (p *parser) insert() (Stmt, error) {
	ins := &Insert{}
	if p.next().is("REPLACE") {
		ins.Replace = true
	}
	for p.kw("IGNORE") || p.kw("LOW_PRIORITY") || p.kw("DELAYED") || p.kw("HIGH_PRIORITY") {
		if p.toks[p.i-1].is("IGNORE") {
			ins.Ignore = true
		}
	}
	p.kw("INTO")
	n, err := p.tableName()
	if err != nil {
		return nil, err
	}
	ins.Table = n
	if p.peek().kind == tOp && p.peek().text == "(" && !p.peekAt(1).is("SELECT") {
		if ins.Cols, err = p.identList(); err != nil {
			return nil, err
		}
	}
	switch {
	case p.kw("VALUES"), p.kw("VALUE"):
		for {
			if err := p.expectOp("("); err != nil {
				return nil, err
			}
			var row []Expr
			if !p.op(")") {
				for {
					e, err := p.expr()
					if err != nil {
						return nil, err
					}
					row = append(row, e)
					if !p.op(",") {
						break
					}
				}
				if err := p.expectOp(")"); err != nil {
					return nil, err
				}
			}
			ins.Rows = append(ins.Rows, row)
			if !p.op(",") {
				break
			}
		}
	case p.kw("SET"):
		set, err := p.assignments()
		if err != nil {
			return nil, err
		}
		var row []Expr
		for _, a := range set {
			ins.Cols = append(ins.Cols, a.Col)
			row = append(row, a.Expr)
		}
		ins.Rows = [][]Expr{row}
	case p.peek().is("SELECT") || (p.peek().kind == tOp && p.peek().text == "("):
		sel, err := p.selectExpr()
		if err != nil {
			return nil, err
		}
		ins.Select = sel
	default:
		return nil, p.errf("expected VALUES, SET or SELECT")
	}
	if p.kw("AS") { // INSERT ... VALUES (...) AS new ON DUPLICATE KEY UPDATE x = new.x
		a, err := p.ident()
		if err != nil {
			return nil, err
		}
		ins.Alias = a
	}
	if p.kw("ON", "DUPLICATE", "KEY", "UPDATE") {
		if ins.OnDup, err = p.assignments(); err != nil {
			return nil, err
		}
	}
	return ins, nil
}

func (p *parser) assignments() ([]Assign, error) {
	var out []Assign
	for {
		n, err := p.ident()
		if err != nil {
			return nil, err
		}
		if p.op(".") { // t.col
			if n, err = p.ident(); err != nil {
				return nil, err
			}
		}
		if !p.op("=") && !p.op(":=") {
			return nil, p.errf("expected '='")
		}
		e, err := p.expr()
		if err != nil {
			return nil, err
		}
		out = append(out, Assign{Col: n, Expr: e})
		if !p.op(",") {
			return out, nil
		}
	}
}

func (p *parser) update() (Stmt, error) {
	p.next()
	p.kw("LOW_PRIORITY")
	p.kw("IGNORE")
	n, err := p.tableName()
	if err != nil {
		return nil, err
	}
	u := &Update{Table: n}
	if p.kw("AS") || (p.peek().kind == tIdent && !p.peek().is("SET")) || p.peek().kind == tQuoted {
		if u.Alias, err = p.ident(); err != nil {
			return nil, err
		}
	}
	if p.peek().kind == tOp && p.peek().text == "," || p.peek().is("JOIN") || p.peek().is("LEFT") || p.peek().is("INNER") {
		return nil, p.errf("UPDATE with more than one table is not supported")
	}
	if err := p.expectKw("SET"); err != nil {
		return nil, err
	}
	if u.Set, err = p.assignments(); err != nil {
		return nil, err
	}
	if p.kw("WHERE") {
		if u.Where, err = p.expr(); err != nil {
			return nil, err
		}
	}
	if u.OrderBy, err = p.orderBy(); err != nil {
		return nil, err
	}
	if u.Limit, _, err = p.limit(); err != nil {
		return nil, err
	}
	return u, nil
}

func (p *parser) delete() (Stmt, error) {
	p.next()
	p.kw("LOW_PRIORITY")
	p.kw("QUICK")
	p.kw("IGNORE")
	if err := p.expectKw("FROM"); err != nil {
		return nil, err
	}
	n, err := p.tableName()
	if err != nil {
		return nil, err
	}
	d := &Delete{Table: n}
	if p.peek().kind == tIdent && !p.peek().is("WHERE") && !p.peek().is("ORDER") && !p.peek().is("LIMIT") {
		p.kw("AS")
		if _, err := p.ident(); err != nil {
			return nil, err
		}
	}
	if p.kw("WHERE") {
		if d.Where, err = p.expr(); err != nil {
			return nil, err
		}
	}
	if d.OrderBy, err = p.orderBy(); err != nil {
		return nil, err
	}
	if d.Limit, _, err = p.limit(); err != nil {
		return nil, err
	}
	return d, nil
}

func (p *parser) create() (Stmt, error) {
	p.next()
	p.kw("OR", "REPLACE")
	p.kw("TEMPORARY")
	switch {
	case p.kw("DATABASE"), p.kw("SCHEMA"):
		ifNot := p.kw("IF", "NOT", "EXISTS")
		n, err := p.ident()
		p.skipToEnd()
		return &CreateDatabase{Name: n, IfNotExists: ifNot}, err
	case p.kw("TABLE"):
	case p.peek().is("INDEX") || p.peek().is("UNIQUE") || p.peek().is("FULLTEXT") || p.peek().is("SPATIAL") ||
		p.peek().is("VIEW") || p.peek().is("TRIGGER") || p.peek().is("PROCEDURE") || p.peek().is("FUNCTION") ||
		p.peek().is("EVENT") || p.peek().is("USER") || p.peek().is("ALGORITHM") || p.peek().is("DEFINER"):
		what := strings.ToUpper(p.peek().text)
		if what == "FULLTEXT" || what == "SPATIAL" {
			p.skipToEnd()
			return &Noop{What: "CREATE INDEX"}, nil
		}
		if what == "INDEX" || what == "UNIQUE" {
			return p.createIndex()
		}
		return nil, p.errf("CREATE %s is not supported", what)
	default:
		return nil, p.errf("unsupported CREATE")
	}
	ct := &CreateTable{IfNotExists: p.kw("IF", "NOT", "EXISTS")}
	n, err := p.tableName()
	if err != nil {
		return nil, err
	}
	t := &Table{Name: n}
	ct.Table = t
	if p.kw("LIKE") {
		if ct.Like, err = p.tableName(); err != nil {
			return nil, err
		}
		return ct, nil
	}
	if err := p.expectOp("("); err != nil {
		return nil, err
	}
	for {
		if err := p.tableElement(t); err != nil {
			return nil, err
		}
		if !p.op(",") {
			break
		}
	}
	if err := p.expectOp(")"); err != nil {
		return nil, err
	}
	// table options: ENGINE=InnoDB AUTO_INCREMENT=5 DEFAULT CHARSET=utf8mb4 COMMENT='x'
	for {
		t2 := p.peek()
		if t2.kind == tEOF || (t2.kind == tOp && t2.text == ";") {
			break
		}
		if p.kw("AUTO_INCREMENT") {
			p.op("=")
			n, err := strconv.ParseInt(p.next().text, 10, 64)
			if err == nil {
				t.AutoInc = n
			}
			continue
		}
		if p.kw("COMMENT") {
			p.op("=")
			t.Comment = p.next().text
			continue
		}
		if p.peek().is("AS") || p.peek().is("SELECT") {
			return nil, p.errf("CREATE TABLE ... SELECT is not supported")
		}
		p.next()
	}
	return ct, nil
}

// tableElement parses a column definition or a key definition.
func (p *parser) tableElement(t *Table) error {
	if p.kw("CONSTRAINT") {
		if nt := p.peek(); (nt.kind == tQuoted || nt.kind == tIdent) && !nt.is("PRIMARY") && !nt.is("UNIQUE") && !nt.is("FOREIGN") && !nt.is("CHECK") {
			p.next() // constraint name
		}
	}
	switch {
	case p.kw("PRIMARY", "KEY"):
		p.kw("USING", "BTREE")
		cols, err := p.identList()
		if err != nil {
			return err
		}
		t.PK = cols
		p.skipIndexOptions()
		return nil
	case p.kw("UNIQUE"):
		p.kw("KEY")
		p.kw("INDEX")
		if p.peek().kind != tOp {
			p.next() // index name
		}
		p.kw("USING", "BTREE")
		cols, err := p.identList()
		if err != nil {
			return err
		}
		t.Uniques = append(t.Uniques, cols)
		p.skipIndexOptions()
		return nil
	case p.kw("FULLTEXT"), p.kw("SPATIAL"):
		p.kw("KEY")
		p.kw("INDEX")
		if p.peek().kind != tOp {
			p.next()
		}
		p.skipParens()
		p.skipIndexOptions()
		return nil
	case p.kw("KEY"), p.kw("INDEX"):
		name := ""
		if p.peek().kind != tOp && !p.peek().is("USING") {
			name = p.next().text
		}
		p.kw("USING", "BTREE")
		p.kw("USING", "HASH")
		cols, err := p.identList()
		if err != nil {
			return err
		}
		t.addIndex(name, cols)
		p.skipIndexOptions()
		return nil
	case p.kw("FOREIGN", "KEY"):
		if p.peek().kind != tOp {
			p.next()
		}
		p.skipParens()
		if p.kw("REFERENCES") {
			p.next()
			p.skipParens()
		}
		for p.kw("ON") {
			p.next() // DELETE / UPDATE
			switch {
			case p.kw("CASCADE"), p.kw("RESTRICT"), p.kw("SET", "NULL"), p.kw("NO", "ACTION"), p.kw("SET", "DEFAULT"):
			}
		}
		return nil
	case p.kw("CHECK"):
		p.skipParens()
		return nil
	}
	c, pk, unique, err := p.columnDef()
	if err != nil {
		return err
	}
	t.Columns = append(t.Columns, *c)
	if pk {
		t.PK = []string{c.Name}
	}
	if unique {
		t.Uniques = append(t.Uniques, []string{c.Name})
	}
	return nil
}

func (p *parser) skipIndexOptions() {
	for {
		switch {
		case p.kw("USING", "BTREE"), p.kw("USING", "HASH"):
		case p.kw("COMMENT"):
			p.next()
		case p.kw("KEY_BLOCK_SIZE"):
			p.op("=")
			p.next()
		default:
			return
		}
	}
}

// columnDef parses: name TYPE[(n[,m])] [UNSIGNED] [NOT NULL] [DEFAULT x]
// [AUTO_INCREMENT]
func (p *parser) columnDef() (*Column, bool, bool, error) {
	n, err := p.ident()
	if err != nil {
		return nil, false, false, err
	}
	c := &Column{Name: n}
	tt := p.next()
	if tt.kind != tIdent {
		return nil, false, false, p.errf("expected a column type")
	}
	c.Type = normType(strings.ToUpper(tt.text))
	if c.Type == "DOUBLE" {
		p.kw("PRECISION")
	}
	if c.Type == "CHAR" && p.kw("VARYING") {
		c.Type = "VARCHAR"
	}
	if p.op("(") {
		if c.Type == "ENUM" || c.Type == "SET" {
			for {
				v := p.next()
				c.Enum = append(c.Enum, v.text)
				if !p.op(",") {
					break
				}
			}
		} else {
			c.Len, _ = strconv.Atoi(p.next().text)
			if p.op(",") {
				c.Scale, _ = strconv.Atoi(p.next().text)
			}
		}
		if err := p.expectOp(")"); err != nil {
			return nil, false, false, err
		}
	}
	if c.Type == "BOOLEAN" {
		c.Type, c.Len = "TINYINT", 1
	}
	if c.Type == "DECIMAL" && c.Len == 0 {
		c.Len = 10
	}
	pk, unique := false, false
	for {
		switch {
		case p.kw("UNSIGNED"):
			c.Unsigned = true
		case p.kw("SIGNED"), p.kw("ZEROFILL"), p.kw("BINARY"):
		case p.kw("NOT", "NULL"):
			c.NotNull = true
		case p.kw("NULL"):
		case p.kw("DEFAULT"):
			d, err := p.defaultValue()
			if err != nil {
				return nil, false, false, err
			}
			c.Default = &d
		case p.kw("AUTO_INCREMENT"):
			c.AutoInc = true
		case p.kw("PRIMARY", "KEY"), p.kw("KEY"):
			pk = true
			c.NotNull = true
		case p.kw("UNIQUE"):
			p.kw("KEY")
			unique = true
		case p.kw("COMMENT"):
			c.Comment = p.next().text
		case p.kw("CHARACTER", "SET"), p.kw("CHARSET"), p.kw("COLLATE"):
			p.op("=")
			p.next()
		case p.kw("ON", "UPDATE"):
			p.next()
			p.skipParens()
			c.OnUpdate = true
		case p.kw("GENERATED", "ALWAYS"), p.kw("AS"):
			return nil, false, false, p.errf("generated columns are not supported")
		case p.kw("REFERENCES"):
			p.next()
			p.skipParens()
		case p.kw("CHECK"):
			p.skipParens()
		case p.kw("INVISIBLE"), p.kw("VISIBLE"), p.kw("STORAGE"), p.kw("COLUMN_FORMAT"):
			if p.peek().kind == tIdent {
				p.next()
			}
		default:
			return c, pk, unique, nil
		}
	}
}

// defaultValue returns the DEFAULT literal as text: 'abc', 12, NULL,
// CURRENT_TIMESTAMP
func (p *parser) defaultValue() (string, error) {
	neg := p.op("-")
	t := p.next()
	switch t.kind {
	case tString:
		return "'" + strings.ReplaceAll(t.text, "'", "''") + "'", nil
	case tNumber:
		if neg {
			return "-" + t.text, nil
		}
		return t.text, nil
	case tIdent:
		u := strings.ToUpper(t.text)
		if u == "CURRENT_TIMESTAMP" || u == "NOW" || u == "LOCALTIMESTAMP" || u == "CURRENT_TIMESTAMP()" {
			p.skipParens()
			return "CURRENT_TIMESTAMP", nil
		}
		if u == "NULL" || u == "TRUE" || u == "FALSE" {
			return u, nil
		}
		if u == "CURRENT_DATE" || u == "CURDATE" {
			p.skipParens()
			return "CURRENT_DATE", nil
		}
		return "'" + t.text + "'", nil
	case tOp:
		if t.text == "(" { // DEFAULT (expr): keep the text
			start := t.pos
			depth := 1
			for depth > 0 && p.peek().kind != tEOF {
				x := p.next()
				if x.kind == tOp && x.text == "(" {
					depth++
				} else if x.kind == tOp && x.text == ")" {
					depth--
				}
			}
			return "(" + strings.TrimSpace(p.src[start+1:p.toks[p.i-1].pos]) + ")", nil
		}
	}
	return "", p.errf("bad DEFAULT value")
}

func normType(t string) string {
	switch t {
	case "INTEGER":
		return "INT"
	case "BOOL":
		return "BOOLEAN"
	case "NUMERIC", "DEC", "FIXED":
		return "DECIMAL"
	case "REAL":
		return "DOUBLE"
	case "INT1":
		return "TINYINT"
	case "INT2":
		return "SMALLINT"
	case "INT3", "MIDDLEINT":
		return "MEDIUMINT"
	case "INT4":
		return "INT"
	case "INT8":
		return "BIGINT"
	case "NVARCHAR", "VARCHARACTER", "CHARACTER":
		if t == "CHARACTER" {
			return "CHAR"
		}
		return "VARCHAR"
	case "NCHAR":
		return "CHAR"
	case "SERIAL":
		return "BIGINT"
	case "LONG":
		return "MEDIUMTEXT"
	case "UUID", "INET4", "INET6":
		return "VARCHAR"
	}
	return t
}

func (p *parser) drop() (Stmt, error) {
	p.next()
	p.kw("TEMPORARY")
	switch {
	case p.kw("DATABASE"), p.kw("SCHEMA"):
		ifEx := p.kw("IF", "EXISTS")
		n, err := p.ident()
		return &DropDatabase{Name: n, IfExists: ifEx}, err
	case p.kw("TABLE"), p.kw("TABLES"):
	case p.kw("INDEX"):
		name, err := p.ident()
		if err != nil {
			return nil, err
		}
		if err := p.expectKw("ON"); err != nil {
			return nil, err
		}
		tbl, err := p.tableName()
		p.skipToEnd()
		return &DropIndex{Name: name, Table: tbl}, err
	case p.kw("VIEW"), p.kw("TRIGGER"), p.kw("PROCEDURE"), p.kw("FUNCTION"), p.kw("EVENT"):
		p.skipToEnd()
		return &Noop{What: "DROP"}, nil
	default:
		return nil, p.errf("unsupported DROP")
	}
	d := &DropTable{IfExists: p.kw("IF", "EXISTS")}
	for {
		n, err := p.tableName()
		if err != nil {
			return nil, err
		}
		d.Names = append(d.Names, n)
		if !p.op(",") {
			break
		}
	}
	p.kw("RESTRICT")
	p.kw("CASCADE")
	return d, nil
}

func (p *parser) alter() (Stmt, error) {
	p.next()
	p.kw("ONLINE")
	p.kw("IGNORE")
	if !p.kw("TABLE") {
		p.skipToEnd()
		return &Noop{What: "ALTER"}, nil
	}
	n, err := p.tableName()
	if err != nil {
		return nil, err
	}
	a := &AlterTable{Table: n}
	for {
		act, err := p.alterAction()
		if err != nil {
			return nil, err
		}
		a.Actions = append(a.Actions, act)
		if !p.op(",") {
			break
		}
	}
	return a, nil
}

func (p *parser) alterAction() (AlterAction, error) {
	var a AlterAction
	switch {
	case p.kw("ADD"):
		p.kw("CONSTRAINT")
		if p.peek().kind == tQuoted && (p.peekAt(1).is("PRIMARY") || p.peekAt(1).is("UNIQUE") || p.peekAt(1).is("FOREIGN")) {
			p.next()
		}
		switch {
		case p.kw("PRIMARY", "KEY"):
			p.kw("USING", "BTREE")
			cols, err := p.identList()
			return AlterAction{Kind: "ADDPK", Keys: cols}, err
		case p.kw("UNIQUE"):
			p.kw("KEY")
			p.kw("INDEX")
			p.kw("IF", "NOT", "EXISTS")
			if p.peek().kind != tOp {
				p.next()
			}
			cols, err := p.identList()
			return AlterAction{Kind: "ADDUNIQUE", Keys: cols}, err
		case p.kw("KEY"), p.kw("INDEX"):
			p.kw("IF", "NOT", "EXISTS")
			name := ""
			if p.peek().kind != tOp && !p.peek().is("USING") {
				name = p.next().text
			}
			p.kw("USING", "BTREE")
			p.kw("USING", "HASH")
			cols, err := p.identList()
			p.skipIndexOptions()
			return AlterAction{Kind: "ADDINDEX", Name: name, Keys: cols}, err
		case p.kw("FULLTEXT"), p.kw("SPATIAL"), p.kw("FOREIGN", "KEY"), p.kw("CHECK"):
			p.skipAlterRest()
			return AlterAction{Kind: "IGNORE"}, nil
		}
		p.kw("COLUMN")
		a.Kind = "ADD"
		a.IfNot = p.kw("IF", "NOT", "EXISTS")
		if p.op("(") { // ADD (a INT, b INT): take the first only... handle all
			return a, p.errf("ADD with parentheses is not supported, add one column at a time")
		}
		c, pk, _, err := p.columnDef()
		if err != nil {
			return a, err
		}
		a.Col = c
		if pk {
			a.Keys = []string{c.Name}
		}
	case p.kw("DROP"):
		switch {
		case p.kw("PRIMARY", "KEY"):
			return AlterAction{Kind: "DROPPK"}, nil
		case p.kw("KEY"), p.kw("INDEX"):
			p.kw("IF", "EXISTS")
			n, err := p.ident()
			return AlterAction{Kind: "DROPINDEX", Name: n}, err
		case p.kw("FOREIGN", "KEY"), p.kw("CONSTRAINT"), p.kw("CHECK"):
			p.skipAlterRest()
			return AlterAction{Kind: "IGNORE"}, nil
		}
		p.kw("COLUMN")
		a.Kind = "DROP"
		a.IfExis = p.kw("IF", "EXISTS")
		n, err := p.ident()
		if err != nil {
			return a, err
		}
		a.Name = n
		return a, nil
	case p.kw("MODIFY"):
		p.kw("COLUMN")
		a.Kind = "MODIFY"
		p.kw("IF", "EXISTS")
		c, _, _, err := p.columnDef()
		if err != nil {
			return a, err
		}
		a.Col, a.Name = c, c.Name
	case p.kw("CHANGE"):
		p.kw("COLUMN")
		a.Kind = "CHANGE"
		p.kw("IF", "EXISTS")
		old, err := p.ident()
		if err != nil {
			return a, err
		}
		c, _, _, err := p.columnDef()
		if err != nil {
			return a, err
		}
		a.Col, a.Name = c, old
	case p.kw("RENAME"):
		if p.kw("COLUMN") {
			old, err := p.ident()
			if err != nil {
				return a, err
			}
			if err := p.expectKw("TO"); err != nil {
				return a, err
			}
			nw, err := p.ident()
			return AlterAction{Kind: "RENAMECOL", Name: old, Col: &Column{Name: nw}}, err
		}
		if p.kw("INDEX") || p.kw("KEY") {
			old, err := p.ident()
			if err != nil {
				return a, err
			}
			if err := p.expectKw("TO"); err != nil {
				return a, err
			}
			nw, err := p.ident()
			return AlterAction{Kind: "RENAMEINDEX", Name: old, Col: &Column{Name: nw}}, err
		}
		p.kw("TO")
		p.kw("AS")
		n, err := p.tableName()
		return AlterAction{Kind: "RENAME", Name: n}, err
	case p.kw("AUTO_INCREMENT"):
		p.op("=")
		v, _ := strconv.ParseInt(p.next().text, 10, 64)
		return AlterAction{Kind: "AUTOINC", Value: v}, nil
	case p.kw("ALTER"):
		p.kw("COLUMN")
		col, err := p.ident()
		if err != nil {
			return a, err
		}
		if p.kw("SET", "DEFAULT") {
			d, err := p.defaultValue()
			return AlterAction{Kind: "SETDEFAULT", Name: col, Col: &Column{Default: &d}}, err
		}
		if p.kw("DROP", "DEFAULT") {
			return AlterAction{Kind: "SETDEFAULT", Name: col, Col: &Column{}}, nil
		}
		return a, p.errf("unsupported ALTER COLUMN")
	default:
		// ENGINE=, CONVERT TO CHARACTER SET, ORDER BY, COMMENT=, etc
		p.skipAlterRest()
		return AlterAction{Kind: "IGNORE"}, nil
	}
	if p.kw("FIRST") {
		a.First = true
	} else if p.kw("AFTER") {
		n, err := p.ident()
		if err != nil {
			return a, err
		}
		a.After = n
	}
	return a, nil
}

// skipAlterRest skips to the next top-level comma or the end.
func (p *parser) skipAlterRest() {
	depth := 0
	for {
		t := p.peek()
		if t.kind == tEOF || (t.kind == tOp && t.text == ";" && depth == 0) || (t.kind == tOp && t.text == "," && depth == 0) {
			return
		}
		if t.kind == tOp && t.text == "(" {
			depth++
		}
		if t.kind == tOp && t.text == ")" {
			depth--
		}
		p.i++
	}
}

func (p *parser) show() (Stmt, error) {
	p.next()
	s := &Show{}
	s.Full = p.kw("FULL")
	p.kw("GLOBAL")
	p.kw("SESSION")
	switch {
	case p.kw("TABLES"):
		s.What = "TABLES"
		if p.kw("FROM") || p.kw("IN") {
			p.next()
		}
	case p.kw("DATABASES"), p.kw("SCHEMAS"):
		s.What = "DATABASES"
	case p.kw("COLUMNS"), p.kw("FIELDS"):
		s.What = "COLUMNS"
		if !p.kw("FROM") && !p.kw("IN") {
			return nil, p.errf("expected FROM")
		}
		n, err := p.tableName()
		if err != nil {
			return nil, err
		}
		s.Table = n
		if p.kw("FROM") || p.kw("IN") {
			p.next()
		}
	case p.kw("CREATE", "TABLE"):
		s.What = "CREATE TABLE"
		n, err := p.tableName()
		if err != nil {
			return nil, err
		}
		s.Table = n
	case p.kw("CREATE", "DATABASE"):
		s.What = "CREATE DATABASE"
		p.kw("IF", "NOT", "EXISTS")
		s.Table, _ = p.ident()
	case p.kw("INDEX"), p.kw("INDEXES"), p.kw("KEYS"):
		s.What = "INDEX"
		if p.kw("FROM") || p.kw("IN") {
			s.Table, _ = p.tableName()
		}
		if p.kw("FROM") || p.kw("IN") {
			p.next()
		}
	case p.kw("TABLE", "STATUS"):
		s.What = "TABLE STATUS"
		if p.kw("FROM") || p.kw("IN") {
			p.next()
		}
	case p.kw("VARIABLES"):
		s.What = "VARIABLES"
	case p.kw("STATUS"):
		s.What = "STATUS"
	case p.kw("WARNINGS"), p.kw("ERRORS"):
		s.What = "WARNINGS"
		p.skipToEnd()
	case p.kw("ENGINES"), p.kw("STORAGE", "ENGINES"):
		s.What = "ENGINES"
	case p.kw("COLLATION"):
		s.What = "COLLATION"
	case p.kw("CHARACTER", "SET"), p.kw("CHARSET"):
		s.What = "CHARSET"
	case p.kw("PROCESSLIST"):
		s.What = "PROCESSLIST"
	case p.kw("TRIGGERS"), p.kw("EVENTS"), p.kw("PLUGINS"), p.kw("GRANTS"), p.kw("PROCEDURE", "STATUS"), p.kw("FUNCTION", "STATUS"), p.kw("PRIVILEGES"), p.kw("MASTER", "STATUS"), p.kw("SLAVE", "STATUS"), p.kw("REPLICA", "STATUS"), p.kw("BINARY", "LOGS"), p.kw("OPEN", "TABLES"):
		s.What = "EMPTY"
		p.skipToEnd()
		return s, nil
	default:
		return nil, p.errf("unsupported SHOW")
	}
	if p.kw("LIKE") {
		t := p.next()
		s.Like = t.text
	} else if p.kw("WHERE") {
		w, err := p.expr()
		if err != nil {
			return nil, err
		}
		s.Where = w
	}
	return s, nil
}

func (p *parser) set() (Stmt, error) {
	p.next()
	s := &SetStmt{}
	if p.kw("NAMES") || p.kw("CHARACTER", "SET") || p.kw("CHARSET") || p.kw("TRANSACTION") || p.kw("PASSWORD") ||
		p.kw("SESSION", "TRANSACTION") || p.kw("GLOBAL", "TRANSACTION") || p.kw("ROLE") || p.kw("DEFAULT", "ROLE") {
		p.skipToEnd()
		return s, nil
	}
	for {
		p.kw("SESSION")
		p.kw("GLOBAL")
		p.kw("LOCAL")
		p.kw("PERSIST")
		var name string
		t := p.next()
		switch t.kind {
		case tVar:
			name = "@" + t.text
			if strings.HasPrefix(p.src[t.pos:], "@@") {
				name = t.text
			}
		case tIdent, tQuoted:
			name = strings.ToLower(t.text)
			if p.op(".") {
				name = strings.ToLower(p.next().text)
			}
		default:
			return nil, p.errf("expected a variable")
		}
		if !p.op("=") && !p.op(":=") {
			return nil, p.errf("expected '='")
		}
		e, err := p.expr()
		if err != nil {
			return nil, err
		}
		s.Vars = append(s.Vars, Assign{Col: name, Expr: e})
		if !p.op(",") {
			return s, nil
		}
	}
}

// expressions

func (p *parser) expr() (Expr, error) { return p.orExpr() }

func (p *parser) orExpr() (Expr, error) {
	l, err := p.xorExpr()
	if err != nil {
		return nil, err
	}
	for p.kw("OR") || p.op("||") {
		r, err := p.xorExpr()
		if err != nil {
			return nil, err
		}
		l = &Binary{Op: "OR", L: l, R: r}
	}
	return l, nil
}

func (p *parser) xorExpr() (Expr, error) {
	l, err := p.andExpr()
	if err != nil {
		return nil, err
	}
	for p.kw("XOR") {
		r, err := p.andExpr()
		if err != nil {
			return nil, err
		}
		l = &Binary{Op: "XOR", L: l, R: r}
	}
	return l, nil
}

func (p *parser) andExpr() (Expr, error) {
	l, err := p.notExpr()
	if err != nil {
		return nil, err
	}
	for p.kw("AND") || p.op("&&") {
		r, err := p.notExpr()
		if err != nil {
			return nil, err
		}
		l = &Binary{Op: "AND", L: l, R: r}
	}
	return l, nil
}

func (p *parser) notExpr() (Expr, error) {
	if p.kw("NOT") {
		x, err := p.notExpr()
		if err != nil {
			return nil, err
		}
		return &Unary{Op: "NOT", X: x}, nil
	}
	return p.predicate()
}

func (p *parser) predicate() (Expr, error) {
	if p.kw("EXISTS") {
		if err := p.expectOp("("); err != nil {
			return nil, err
		}
		sub, err := p.selectExpr()
		if err != nil {
			return nil, err
		}
		return &Exists{Sel: sub}, p.expectOp(")")
	}
	l, err := p.bitOr()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind == tOp {
			switch t.text {
			case "=", "<>", "!=", "<", "<=", ">", ">=", "<=>":
				p.i++
				op := t.text
				if op == "!=" {
					op = "<>"
				}
				// x = ANY (SELECT ...) is rare; not supported
				r, err := p.bitOr()
				if err != nil {
					return nil, err
				}
				l = &Binary{Op: op, L: l, R: r}
				continue
			}
		}
		if p.kw("IS") {
			not := p.kw("NOT")
			switch {
			case p.kw("NULL"), p.kw("UNKNOWN"):
				l = &IsNull{X: l, Not: not}
			case p.kw("TRUE"):
				l = &Binary{Op: "<=>", L: &Unary{Op: "TRUTH", X: l}, R: &Lit{V: int64(1)}}
				if not {
					l = &Unary{Op: "NOT", X: l}
				}
			case p.kw("FALSE"):
				l = &Binary{Op: "<=>", L: &Unary{Op: "TRUTH", X: l}, R: &Lit{V: int64(0)}}
				if not {
					l = &Unary{Op: "NOT", X: l}
				}
			default:
				return nil, p.errf("expected NULL after IS")
			}
			continue
		}
		not := false
		save := p.i
		if p.kw("NOT") {
			not = true
		}
		switch {
		case p.kw("IN"):
			in := &InExpr{X: l, Not: not}
			if err := p.expectOp("("); err != nil {
				return nil, err
			}
			if p.peek().is("SELECT") {
				sub, err := p.selectExpr()
				if err != nil {
					return nil, err
				}
				in.Sub = sub
			} else if !(p.peek().kind == tOp && p.peek().text == ")") {
				for {
					e, err := p.expr()
					if err != nil {
						return nil, err
					}
					in.List = append(in.List, e)
					if !p.op(",") {
						break
					}
				}
			}
			if err := p.expectOp(")"); err != nil {
				return nil, err
			}
			l = in
			continue
		case p.kw("BETWEEN"):
			lo, err := p.bitOr()
			if err != nil {
				return nil, err
			}
			if err := p.expectKw("AND"); err != nil {
				return nil, err
			}
			hi, err := p.bitOr()
			if err != nil {
				return nil, err
			}
			l = &Between{X: l, Lo: lo, Hi: hi, Not: not}
			continue
		case p.kw("LIKE"):
			pat, err := p.bitOr()
			if err != nil {
				return nil, err
			}
			if p.kw("ESCAPE") {
				p.next()
			}
			l = &Like{X: l, Pat: pat, Not: not}
			continue
		case p.kw("REGEXP"), p.kw("RLIKE"):
			pat, err := p.bitOr()
			if err != nil {
				return nil, err
			}
			var e Expr = &Func{Name: "REGEXP_LIKE", Args: []Expr{l, pat}}
			if not {
				e = &Unary{Op: "NOT", X: e}
			}
			l = e
			continue
		case p.kw("SOUNDS", "LIKE"):
			return nil, p.errf("SOUNDS LIKE is not supported")
		}
		p.i = save
		return l, nil
	}
}

func (p *parser) bitOr() (Expr, error) {
	l, err := p.additive()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind == tOp && (t.text == "|" || t.text == "&" || t.text == "^" || t.text == "<<" || t.text == ">>") {
			p.i++
			r, err := p.additive()
			if err != nil {
				return nil, err
			}
			l = &Binary{Op: t.text, L: l, R: r}
			continue
		}
		return l, nil
	}
}

func (p *parser) additive() (Expr, error) {
	l, err := p.multiplicative()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind == tOp && (t.text == "+" || t.text == "-") {
			p.i++
			if p.peek().is("INTERVAL") {
				p.next()
				iv, unit, err := p.interval()
				if err != nil {
					return nil, err
				}
				name := "DATE_ADD"
				if t.text == "-" {
					name = "DATE_SUB"
				}
				l = &Func{Name: name, Args: []Expr{l, iv, &Lit{V: unit}}}
				continue
			}
			r, err := p.multiplicative()
			if err != nil {
				return nil, err
			}
			l = &Binary{Op: t.text, L: l, R: r}
			continue
		}
		return l, nil
	}
}

func (p *parser) interval() (Expr, string, error) {
	e, err := p.additiveNoInterval()
	if err != nil {
		return nil, "", err
	}
	u := p.next()
	if u.kind != tIdent {
		return nil, "", p.errf("expected an interval unit")
	}
	return e, strings.ToUpper(u.text), nil
}

func (p *parser) additiveNoInterval() (Expr, error) { return p.multiplicative() }

func (p *parser) multiplicative() (Expr, error) {
	l, err := p.unary()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		var op string
		switch {
		case t.kind == tOp && (t.text == "*" || t.text == "/" || t.text == "%"):
			op = t.text
		case t.is("DIV"):
			op = "DIV"
		case t.is("MOD"):
			op = "%"
		default:
			return l, nil
		}
		p.i++
		r, err := p.unary()
		if err != nil {
			return nil, err
		}
		l = &Binary{Op: op, L: l, R: r}
	}
}

func (p *parser) unary() (Expr, error) {
	t := p.peek()
	if t.kind == tOp && (t.text == "-" || t.text == "+" || t.text == "~" || t.text == "!") {
		p.i++
		x, err := p.unary()
		if err != nil {
			return nil, err
		}
		if t.text == "+" {
			return x, nil
		}
		if t.text == "!" {
			return &Unary{Op: "NOT", X: x}, nil
		}
		if lit, ok := x.(*Lit); ok && t.text == "-" {
			switch v := lit.V.(type) {
			case int64:
				return &Lit{V: -v}, nil
			case float64:
				return &Lit{V: -v}, nil
			case Dec:
				return &Lit{V: Dec("-" + string(v))}, nil
			case uint64:
				if v == 1<<63 {
					return &Lit{V: int64(-1 << 63)}, nil
				}
			}
		}
		return &Unary{Op: t.text, X: x}, nil
	}
	if p.kw("BINARY") {
		return p.unary()
	}
	return p.postfix()
}

func (p *parser) postfix() (Expr, error) {
	e, err := p.primary()
	if err != nil {
		return nil, err
	}
	for {
		switch {
		case p.op("->>"):
			path := p.next()
			e = &Func{Name: "JSON_UNQUOTE", Args: []Expr{&Func{Name: "JSON_EXTRACT", Args: []Expr{e, &Lit{V: path.text}}}}}
		case p.op("->"):
			path := p.next()
			e = &Func{Name: "JSON_EXTRACT", Args: []Expr{e, &Lit{V: path.text}}}
		case p.kw("COLLATE"):
			p.next()
		default:
			return e, nil
		}
	}
}

func (p *parser) primary() (Expr, error) {
	t := p.peek()
	switch t.kind {
	case tNumber:
		p.i++
		return &Lit{V: parseNumber(t.text)}, nil
	case tString:
		p.i++
		s := t.text
		// 'a' 'b' concatenates adjacent strings
		for p.peek().kind == tString {
			s += p.next().text
		}
		return &Lit{V: s}, nil
	case tParam:
		p.i++
		n := p.params
		p.params++
		return &Param{N: n}, nil
	case tVar:
		p.i++
		name := t.text
		if !strings.HasPrefix(p.src[t.pos:], "@@") {
			name = "@" + name
		}
		return &Var{Name: name}, nil
	case tOp:
		if t.text == "(" {
			p.i++
			if p.peek().is("SELECT") {
				sub, err := p.selectExpr()
				if err != nil {
					return nil, err
				}
				return &SubQuery{Sel: sub}, p.expectOp(")")
			}
			e, err := p.expr()
			if err != nil {
				return nil, err
			}
			if p.op(",") { // row constructor (a, b): only used in IN lists, keep the first
				return nil, p.errf("row values are not supported")
			}
			return e, p.expectOp(")")
		}
		return nil, p.errf("unexpected '%s'", t.text)
	case tQuoted:
		return p.columnRef()
	case tIdent:
		u := strings.ToUpper(t.text)
		switch u {
		case "NULL":
			p.i++
			return &Lit{V: nil}, nil
		case "TRUE":
			p.i++
			return &Lit{V: int64(1)}, nil
		case "FALSE":
			p.i++
			return &Lit{V: int64(0)}, nil
		case "DEFAULT":
			if !(p.peekAt(1).kind == tOp && p.peekAt(1).text == "(") {
				p.i++
				return &Default{}, nil
			}
		case "CASE":
			return p.caseExpr()
		case "INTERVAL":
			return nil, p.errf("INTERVAL must follow + or -")
		case "CURRENT_TIMESTAMP", "CURRENT_DATE", "CURRENT_TIME", "LOCALTIME", "LOCALTIMESTAMP", "UTC_TIMESTAMP", "UTC_DATE", "CURRENT_USER":
			if !(p.peekAt(1).kind == tOp && p.peekAt(1).text == "(") {
				p.i++
				return &Func{Name: u}, nil
			}
		case "DATE", "TIMESTAMP", "TIME":
			if p.peekAt(1).kind == tString { // DATE '2024-01-01'
				p.i++
				return &Lit{V: p.next().text}, nil
			}
		case "CAST", "CONVERT":
			if p.peekAt(1).kind == tOp && p.peekAt(1).text == "(" {
				return p.cast(u)
			}
		}
		if p.peekAt(1).kind == tOp && p.peekAt(1).text == "(" {
			return p.function()
		}
		if reserved[u] {
			return nil, p.errf("unexpected keyword %s", t.text)
		}
		return p.columnRef()
	}
	return nil, p.errf("expected an expression")
}

func parseNumber(s string) Value {
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		n, _ := strconv.ParseUint(s[2:], 16, 64)
		return int64(n)
	}
	if !strings.ContainsAny(s, ".eE") {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
		if n, err := strconv.ParseUint(s, 10, 64); err == nil {
			return n
		}
		return Dec(s)
	}
	if strings.ContainsAny(s, "eE") {
		f, _ := strconv.ParseFloat(s, 64)
		return f
	}
	if strings.HasPrefix(s, ".") {
		s = "0" + s
	}
	return Dec(s)
}

func (p *parser) columnRef() (Expr, error) {
	a := p.next().text
	if p.peek().kind == tOp && p.peek().text == "." {
		p.i++
		t := p.next()
		if t.kind != tIdent && t.kind != tQuoted {
			return nil, p.errf("expected a column name")
		}
		b := t.text
		if p.peek().kind == tOp && p.peek().text == "." { // db.table.col
			p.i++
			c := p.next().text
			return &Col{Table: b, Name: c}, nil
		}
		return &Col{Table: a, Name: b}, nil
	}
	return &Col{Name: a}, nil
}

func (p *parser) caseExpr() (Expr, error) {
	p.next()
	c := &Case{}
	if !p.peek().is("WHEN") {
		op, err := p.expr()
		if err != nil {
			return nil, err
		}
		c.Operand = op
	}
	for p.kw("WHEN") {
		cond, err := p.expr()
		if err != nil {
			return nil, err
		}
		if err := p.expectKw("THEN"); err != nil {
			return nil, err
		}
		then, err := p.expr()
		if err != nil {
			return nil, err
		}
		c.Whens = append(c.Whens, When{Cond: cond, Then: then})
	}
	if p.kw("ELSE") {
		e, err := p.expr()
		if err != nil {
			return nil, err
		}
		c.Else = e
	}
	return c, p.expectKw("END")
}

func (p *parser) cast(name string) (Expr, error) {
	p.next()
	p.next() // (
	e, err := p.expr()
	if err != nil {
		return nil, err
	}
	if name == "CONVERT" && p.kw("USING") {
		p.next()
		return e, p.expectOp(")")
	}
	if !p.kw("AS") && !p.op(",") {
		return nil, p.errf("expected AS")
	}
	typ := strings.ToUpper(p.next().text)
	if typ == "UNSIGNED" || typ == "SIGNED" {
		p.kw("INTEGER")
		p.kw("INT")
	}
	if typ == "DOUBLE" {
		p.kw("PRECISION")
	}
	scale := 0
	if p.op("(") {
		p.next()
		if p.op(",") {
			scale, _ = strconv.Atoi(p.next().text)
		}
		if err := p.expectOp(")"); err != nil {
			return nil, err
		}
	}
	p.kw("CHARACTER", "SET")
	p.kw("CHARSET")
	if p.peek().kind == tIdent && !p.peek().is("AS") && !(p.peek().kind == tOp) {
		if p.toks[p.i-1].is("SET") || p.toks[p.i-1].is("CHARSET") {
			p.next()
		}
	}
	return &Func{Name: "CAST", Args: []Expr{e, &Lit{V: typ}, &Lit{V: int64(scale)}}}, p.expectOp(")")
}

func (p *parser) function() (Expr, error) {
	name := strings.ToUpper(p.next().text)
	p.next() // (
	f := &Func{Name: name}
	if p.op(")") {
		return f, nil
	}
	if p.op("*") {
		f.Star = true
		return f, p.expectOp(")")
	}
	if p.kw("DISTINCT") {
		f.Distinct = true
	}
	switch name {
	case "TRIM":
		// TRIM([BOTH|LEADING|TRAILING] [x] FROM s)
		mode := "BOTH"
		if p.kw("LEADING") {
			mode = "LEADING"
		} else if p.kw("TRAILING") {
			mode = "TRAILING"
		} else {
			p.kw("BOTH")
		}
		var what Expr
		if !p.kw("FROM") {
			e, err := p.expr()
			if err != nil {
				return nil, err
			}
			if p.kw("FROM") {
				what = e
				s, err := p.expr()
				if err != nil {
					return nil, err
				}
				f.Args = []Expr{s, &Lit{V: mode}, what}
				return f, p.expectOp(")")
			}
			f.Args = []Expr{e, &Lit{V: mode}}
			return f, p.expectOp(")")
		}
		s, err := p.expr()
		if err != nil {
			return nil, err
		}
		f.Args = []Expr{s, &Lit{V: mode}}
		return f, p.expectOp(")")
	case "EXTRACT":
		unit := strings.ToUpper(p.next().text)
		if err := p.expectKw("FROM"); err != nil {
			return nil, err
		}
		e, err := p.expr()
		if err != nil {
			return nil, err
		}
		f.Args = []Expr{&Lit{V: unit}, e}
		return f, p.expectOp(")")
	case "DATE_ADD", "DATE_SUB", "ADDDATE", "SUBDATE":
		d, err := p.expr()
		if err != nil {
			return nil, err
		}
		if err := p.expectOp(","); err != nil {
			return nil, err
		}
		if p.kw("INTERVAL") {
			iv, unit, err := p.interval()
			if err != nil {
				return nil, err
			}
			if name == "ADDDATE" {
				name = "DATE_ADD"
			}
			if name == "SUBDATE" {
				name = "DATE_SUB"
			}
			return &Func{Name: name, Args: []Expr{d, iv, &Lit{V: unit}}}, p.expectOp(")")
		}
		n, err := p.expr()
		if err != nil {
			return nil, err
		}
		if name == "ADDDATE" {
			name = "DATE_ADD"
		}
		if name == "SUBDATE" {
			name = "DATE_SUB"
		}
		return &Func{Name: name, Args: []Expr{d, n, &Lit{V: "DAY"}}}, p.expectOp(")")
	case "VALUES", "VALUE":
		n, err := p.ident()
		if err != nil {
			return nil, err
		}
		if p.op(".") {
			if n, err = p.ident(); err != nil {
				return nil, err
			}
		}
		return &ValuesRef{Name: n}, p.expectOp(")")
	case "GROUP_CONCAT":
		for {
			e, err := p.expr()
			if err != nil {
				return nil, err
			}
			f.Args = append(f.Args, e)
			if !p.op(",") {
				break
			}
		}
		if p.kw("ORDER", "BY") {
			for {
				if _, err := p.expr(); err != nil {
					return nil, err
				}
				p.kw("ASC")
				p.kw("DESC")
				if !p.op(",") {
					break
				}
			}
		}
		sep := Expr(&Lit{V: ","})
		if p.kw("SEPARATOR") {
			sep = &Lit{V: p.next().text}
		}
		f.Args = append([]Expr{sep}, f.Args...)
		return f, p.expectOp(")")
	}
	for {
		e, err := p.expr()
		if err != nil {
			return nil, err
		}
		f.Args = append(f.Args, e)
		if !p.op(",") {
			break
		}
	}
	return f, p.expectOp(")")
}

// createIndex parses CREATE [UNIQUE] INDEX name [USING BTREE] ON table (cols)
func (p *parser) createIndex() (Stmt, error) {
	ci := &CreateIndex{Unique: p.kw("UNIQUE")}
	if err := p.expectKw("INDEX"); err != nil {
		return nil, err
	}
	ci.IfNotExists = p.kw("IF", "NOT", "EXISTS")
	n, err := p.ident()
	if err != nil {
		return nil, err
	}
	ci.Name = n
	p.kw("USING", "BTREE")
	p.kw("USING", "HASH")
	if err := p.expectKw("ON"); err != nil {
		return nil, err
	}
	if ci.Table, err = p.tableName(); err != nil {
		return nil, err
	}
	if ci.Cols, err = p.identList(); err != nil {
		return nil, err
	}
	p.skipToEnd()
	return ci, nil
}
