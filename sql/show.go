package sql

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// vcols makes column definitions for virtual tables: "NAME" is text, "NAME:i" a
// number
func vcols(specs ...string) []Column {
	out := make([]Column, len(specs))
	for i, s := range specs {
		name, kind, _ := strings.Cut(s, ":")
		switch kind {
		case "i":
			out[i] = Column{Name: name, Type: "BIGINT", Len: 21}
		default:
			out[i] = Column{Name: name, Type: "VARCHAR", Len: 255}
		}
	}
	return out
}

func resultOf(cols []Column, rows [][]Value) *Result {
	res := &Result{Rows: rows}
	if res.Rows == nil {
		res.Rows = [][]Value{}
	}
	for _, c := range cols {
		res.Columns = append(res.Columns, ColumnInfo{Name: c.Name, OrgName: c.Name, Type: c.Type, Len: c.Len})
	}
	return res
}

func nullable(s string) Value {
	if s == "" {
		return nil
	}
	return s
}

// tableList lists the tables with their definitions.
func (r *run) tableList() ([]*Table, error) {
	var out []*Table
	names := r.tx.CollectionsTx()
	sort.Strings(names)
	for _, n := range names {
		t, err := r.table(n)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

func defaultText(c *Column) Value {
	if c.Default == nil {
		return nil
	}
	d := *c.Default
	if strings.EqualFold(d, "NULL") {
		return nil
	}
	if strings.HasPrefix(d, "'") && strings.HasSuffix(d, "'") && len(d) >= 2 {
		return strings.ReplaceAll(d[1:len(d)-1], "''", "'")
	}
	return d
}

func columnKey(t *Table, c *Column) string {
	for _, k := range t.PK {
		if strings.EqualFold(k, c.Name) {
			return "PRI"
		}
	}
	for _, u := range t.Uniques {
		if strings.EqualFold(u[0], c.Name) {
			if len(u) == 1 {
				return "UNI"
			}
			return "MUL"
		}
	}
	for _, ix := range t.Indexes {
		if strings.EqualFold(ix.Cols[0], c.Name) {
			return "MUL"
		}
	}
	return ""
}

func columnExtra(c *Column) string {
	switch {
	case c.AutoInc:
		return "auto_increment"
	case c.OnUpdate:
		if c.Default != nil && *c.Default == "CURRENT_TIMESTAMP" {
			return "DEFAULT_GENERATED on update CURRENT_TIMESTAMP"
		}
		return "on update CURRENT_TIMESTAMP"
	case c.Default != nil && (*c.Default == "CURRENT_TIMESTAMP" || strings.HasPrefix(*c.Default, "(")):
		return "DEFAULT_GENERATED"
	}
	return ""
}

func charsetOf(c *Column) (Value, Value) {
	if c.isText() && c.Type != "JSON" {
		return "utf8mb4", "utf8mb4_general_ci"
	}
	return nil, nil
}

func quoteIdent(s string) string { return "`" + strings.ReplaceAll(s, "`", "``") + "`" }

func quoteStr(s string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), "'", "''") + "'"
}

func identList(keys []string) string {
	q := make([]string, len(keys))
	for i, k := range keys {
		q[i] = quoteIdent(k)
	}
	return strings.Join(q, ",")
}

// CreateTableSQL is the table as SHOW CREATE TABLE prints it.
func CreateTableSQL(t *Table) string {
	var b strings.Builder
	b.WriteString("CREATE TABLE " + quoteIdent(t.Name) + " (\n")
	var lines []string
	for i := range t.Columns {
		c := &t.Columns[i]
		l := "  " + quoteIdent(c.Name) + " " + c.TypeText()
		if c.NotNull {
			l += " NOT NULL"
		}
		if c.AutoInc {
			l += " AUTO_INCREMENT"
		}
		if c.Default != nil {
			l += " DEFAULT " + *c.Default
		} else if !c.NotNull && !c.AutoInc && c.Type != "" && !strings.HasSuffix(c.Type, "TEXT") && !strings.HasSuffix(c.Type, "BLOB") && c.Type != "JSON" {
			l += " DEFAULT NULL"
		}
		if c.OnUpdate {
			l += " ON UPDATE CURRENT_TIMESTAMP"
		}
		if c.Comment != "" {
			l += " COMMENT " + quoteStr(c.Comment)
		}
		lines = append(lines, l)
	}
	if len(t.PK) > 0 {
		lines = append(lines, "  PRIMARY KEY ("+identList(t.PK)+")")
	}
	for _, u := range t.Uniques {
		lines = append(lines, "  UNIQUE KEY "+quoteIdent(u[0])+" ("+identList(u)+")")
	}
	for _, ix := range t.Indexes {
		lines = append(lines, "  KEY "+quoteIdent(ix.Name)+" ("+identList(ix.Cols)+")")
	}
	b.WriteString(strings.Join(lines, ",\n"))
	b.WriteString("\n) ENGINE=InnoDB")
	if t.AutoInc > 1 {
		b.WriteString(fmt.Sprintf(" AUTO_INCREMENT=%d", t.AutoInc))
	}
	b.WriteString(" DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci")
	if t.Comment != "" {
		b.WriteString(" COMMENT=" + quoteStr(t.Comment))
	}
	return b.String()
}

func (r *run) filterShow(res *Result, like string, where Expr) (*Result, error) {
	if like == "" && where == nil {
		return res, nil
	}
	t := &Table{Name: "show", virtual: true}
	for _, c := range res.Columns {
		t.Columns = append(t.Columns, Column{Name: c.Name, Type: c.Type})
	}
	ev := &evaluator{run: r}
	kept := res.Rows[:0]
	for _, row := range res.Rows {
		if like != "" && !likeMatch(toText(row[0]), like) {
			continue
		}
		if where != nil {
			v, err := ev.eval(where, &scope{rows: []*boundRow{{alias: "show", table: t, vals: row}}})
			if err != nil {
				return nil, err
			}
			if b, _ := truthy(v); !b {
				continue
			}
		}
		kept = append(kept, row)
	}
	res.Rows = kept
	return res, nil
}

func (r *run) show(n *Show) (*Result, error) {
	var res *Result
	dbn := r.sess.dbName()
	switch n.What {
	case "TABLES":
		tables, err := r.tableList()
		if err != nil {
			return nil, err
		}
		cols := vcols("Tables_in_" + dbn)
		if n.Full {
			cols = vcols("Tables_in_"+dbn, "Table_type")
		}
		var rows [][]Value
		for _, t := range tables {
			if n.Full {
				rows = append(rows, []Value{t.Name, "BASE TABLE"})
			} else {
				rows = append(rows, []Value{t.Name})
			}
		}
		res = resultOf(cols, rows)
	case "DATABASES":
		res = resultOf(vcols("Database"), [][]Value{{"information_schema"}, {dbn}})
	case "CREATE DATABASE":
		res = resultOf(vcols("Database", "Create Database"), [][]Value{{n.Table,
			"CREATE DATABASE " + quoteIdent(n.Table) + " /*!40100 DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci */"}})
	case "COLUMNS":
		t, err := r.table(n.Table)
		if err != nil {
			return nil, err
		}
		var rows [][]Value
		for i := range t.Columns {
			c := &t.Columns[i]
			null := "YES"
			if c.NotNull {
				null = "NO"
			}
			_, coll := charsetOf(c)
			if n.Full {
				rows = append(rows, []Value{c.Name, c.TypeText(), coll, null, columnKey(t, c), defaultText(c), columnExtra(c), "select,insert,update,references", c.Comment})
			} else {
				rows = append(rows, []Value{c.Name, c.TypeText(), null, columnKey(t, c), defaultText(c), columnExtra(c)})
			}
		}
		if n.Full {
			res = resultOf(vcols("Field", "Type", "Collation", "Null", "Key", "Default", "Extra", "Privileges", "Comment"), rows)
		} else {
			res = resultOf(vcols("Field", "Type", "Null", "Key", "Default", "Extra"), rows)
		}
	case "CREATE TABLE":
		t, err := r.table(n.Table)
		if err != nil {
			return nil, err
		}
		res = resultOf(vcols("Table", "Create Table"), [][]Value{{t.Name, CreateTableSQL(t)}})
	case "INDEX":
		t, err := r.table(n.Table)
		if err != nil {
			return nil, err
		}
		var rows [][]Value
		add := func(name string, unique bool, keys []string) {
			nu := int64(1)
			if unique {
				nu = 0
			}
			for i, k := range keys {
				rows = append(rows, []Value{t.Name, nu, name, int64(i + 1), k, "A", int64(r.tx.CountDocs(t.Name)), nil, nil, "", "BTREE", "", "", "YES"})
			}
		}
		if len(t.PK) > 0 {
			add("PRIMARY", true, t.PK)
		}
		for _, u := range t.Uniques {
			add(u[0], true, u)
		}
		for _, ix := range t.Indexes {
			add(ix.Name, false, ix.Cols)
		}
		res = resultOf(vcols("Table", "Non_unique:i", "Key_name", "Seq_in_index:i", "Column_name", "Collation", "Cardinality:i", "Sub_part:i", "Packed", "Null", "Index_type", "Comment", "Index_comment", "Visible"), rows)
	case "TABLE STATUS":
		tables, err := r.tableList()
		if err != nil {
			return nil, err
		}
		var rows [][]Value
		for _, t := range tables {
			var ai Value
			if autoIncCol(t) >= 0 {
				ai = t.AutoInc
			}
			rows = append(rows, []Value{t.Name, "InnoDB", int64(10), "Dynamic", int64(r.tx.CountDocs(t.Name)), int64(0), int64(0), int64(0), int64(0), int64(0), ai, nil, nil, nil, "utf8mb4_general_ci", nil, "", t.Comment})
		}
		res = resultOf(vcols("Name", "Engine", "Version:i", "Row_format", "Rows:i", "Avg_row_length:i", "Data_length:i", "Max_data_length:i", "Index_length:i", "Data_free:i", "Auto_increment:i", "Create_time", "Update_time", "Check_time", "Collation", "Checksum:i", "Create_options", "Comment"), rows)
	case "VARIABLES":
		vars := map[string]Value{}
		for k, v := range systemVars() {
			vars[k] = v
		}
		for k, v := range r.sess.vars {
			if !strings.HasPrefix(k, "@") {
				vars[k] = v
			}
		}
		vars["autocommit"] = r.sess.variable("autocommit")
		names := make([]string, 0, len(vars))
		for k := range vars {
			names = append(names, k)
		}
		sort.Strings(names)
		var rows [][]Value
		for _, k := range names {
			v := vars[k]
			if k == "autocommit" {
				if b, _ := truthy(v); b {
					v = "ON"
				} else {
					v = "OFF"
				}
			}
			var s Value
			if v != nil {
				s = toText(v)
			}
			rows = append(rows, []Value{k, s})
		}
		res = resultOf(vcols("Variable_name", "Value"), rows)
	case "STATUS":
		sessMu.Lock()
		threads := len(sessions)
		sessMu.Unlock()
		res = resultOf(vcols("Variable_name", "Value"), [][]Value{
			{"Threads_connected", fmt.Sprint(threads)},
			{"Uptime", fmt.Sprint(int64(time.Since(startTime).Seconds()))},
		})
	case "WARNINGS":
		res = resultOf(vcols("Level", "Code:i", "Message"), nil)
	case "ENGINES":
		res = resultOf(vcols("Engine", "Support", "Comment", "Transactions", "XA", "Savepoints"),
			[][]Value{{"InnoDB", "DEFAULT", "DuoDB storage (documents + key-value, WAL)", "YES", "NO", "NO"}})
	case "COLLATION":
		res = resultOf(vcols("Collation", "Charset", "Id:i", "Default", "Compiled", "Sortlen:i", "Pad_attribute"), [][]Value{
			{"utf8mb4_general_ci", "utf8mb4", int64(45), "Yes", "Yes", int64(1), "PAD SPACE"},
			{"utf8mb4_bin", "utf8mb4", int64(46), "", "Yes", int64(1), "PAD SPACE"},
			{"utf8mb4_unicode_ci", "utf8mb4", int64(224), "", "Yes", int64(8), "PAD SPACE"},
			{"utf8mb4_0900_ai_ci", "utf8mb4", int64(255), "", "Yes", int64(0), "NO PAD"},
			{"binary", "binary", int64(63), "Yes", "Yes", int64(1), "NO PAD"},
		})
	case "CHARSET":
		res = resultOf(vcols("Charset", "Description", "Default collation", "Maxlen:i"), [][]Value{
			{"utf8mb4", "UTF-8 Unicode", "utf8mb4_general_ci", int64(4)},
			{"utf8mb3", "UTF-8 Unicode", "utf8mb3_general_ci", int64(3)},
			{"latin1", "cp1252 West European", "latin1_swedish_ci", int64(1)},
			{"binary", "Binary pseudo charset", "binary", int64(1)},
		})
	case "PROCESSLIST":
		res = resultOf(vcols("Id:i", "User", "Host", "db", "Command", "Time:i", "State", "Info"), processRows())
	default: // EMPTY
		res = resultOf(vcols("Value"), nil)
	}
	return r.filterShow(res, n.Like, n.Where)
}

var startTime = time.Now()

func processRows() [][]Value {
	sessMu.Lock()
	defer sessMu.Unlock()
	var rows [][]Value
	for _, s := range sessions {
		cmd, _ := s.command.Load().(string)
		rows = append(rows, []Value{int64(s.ID), s.User, s.Host, nullable(s.DB), cmd, int64(time.Since(s.started).Seconds()), "", nil})
	}
	sort.Slice(rows, func(a, b int) bool { return rows[a][0].(int64) < rows[b][0].(int64) })
	return rows
}

// systemTable builds information_schema (and empty mysql.*,
// performance_schema.*) tables that tools like HeidiSQL query
func (s *Session) systemTable(r *run, name, schema string) (*Table, error) {
	t := &Table{Name: name, virtual: true}
	dbn := s.dbName()
	if schema != "information_schema" {
		t.inferred = true // every column reads as NULL
		return t, nil
	}
	switch name {
	case "schemata":
		t.Columns = vcols("CATALOG_NAME", "SCHEMA_NAME", "DEFAULT_CHARACTER_SET_NAME", "DEFAULT_COLLATION_NAME", "SQL_PATH", "DEFAULT_ENCRYPTION")
		for _, n := range []string{"information_schema", dbn} {
			t.virt = append(t.virt, []Value{"def", n, "utf8mb4", "utf8mb4_general_ci", nil, "NO"})
		}
	case "tables":
		t.Columns = vcols("TABLE_CATALOG", "TABLE_SCHEMA", "TABLE_NAME", "TABLE_TYPE", "ENGINE", "VERSION:i", "ROW_FORMAT", "TABLE_ROWS:i", "AVG_ROW_LENGTH:i", "DATA_LENGTH:i", "MAX_DATA_LENGTH:i", "INDEX_LENGTH:i", "DATA_FREE:i", "AUTO_INCREMENT:i", "CREATE_TIME", "UPDATE_TIME", "CHECK_TIME", "TABLE_COLLATION", "CHECKSUM:i", "CREATE_OPTIONS", "TABLE_COMMENT")
		tables, err := r.tableList()
		if err != nil {
			return nil, err
		}
		for _, tb := range tables {
			var ai Value
			if autoIncCol(tb) >= 0 {
				ai = tb.AutoInc
			}
			t.virt = append(t.virt, []Value{"def", dbn, tb.Name, "BASE TABLE", "InnoDB", int64(10), "Dynamic", int64(r.tx.CountDocs(tb.Name)), int64(0), int64(0), int64(0), int64(0), int64(0), ai, nil, nil, nil, "utf8mb4_general_ci", nil, "", tb.Comment})
		}
	case "columns":
		t.Columns = vcols("TABLE_CATALOG", "TABLE_SCHEMA", "TABLE_NAME", "COLUMN_NAME", "ORDINAL_POSITION:i", "COLUMN_DEFAULT", "IS_NULLABLE", "DATA_TYPE", "CHARACTER_MAXIMUM_LENGTH:i", "CHARACTER_OCTET_LENGTH:i", "NUMERIC_PRECISION:i", "NUMERIC_SCALE:i", "DATETIME_PRECISION:i", "CHARACTER_SET_NAME", "COLLATION_NAME", "COLUMN_TYPE", "COLUMN_KEY", "EXTRA", "PRIVILEGES", "COLUMN_COMMENT", "GENERATION_EXPRESSION", "SRS_ID:i")
		tables, err := r.tableList()
		if err != nil {
			return nil, err
		}
		for _, tb := range tables {
			for i := range tb.Columns {
				c := &tb.Columns[i]
				null := "YES"
				if c.NotNull {
					null = "NO"
				}
				var maxLen, octets, prec, scale Value
				switch {
				case c.isText() && c.Len > 0:
					maxLen, octets = int64(c.Len), int64(c.Len*4)
				case c.isInt():
					prec, scale = int64(intPrecision(c.Type)), int64(0)
				case c.Type == "DECIMAL":
					prec, scale = int64(c.Len), int64(c.Scale)
				}
				cs, coll := charsetOf(c)
				dt := strings.ToLower(c.Type)
				if dt == "" {
					dt = "json"
				}
				t.virt = append(t.virt, []Value{"def", dbn, tb.Name, c.Name, int64(i + 1), defaultText(c), null, dt, maxLen, octets, prec, scale, nil, cs, coll, c.TypeText(), columnKey(tb, c), columnExtra(c), "select,insert,update,references", c.Comment, "", nil})
			}
		}
	case "statistics":
		t.Columns = vcols("TABLE_CATALOG", "TABLE_SCHEMA", "TABLE_NAME", "NON_UNIQUE:i", "INDEX_SCHEMA", "INDEX_NAME", "SEQ_IN_INDEX:i", "COLUMN_NAME", "COLLATION", "CARDINALITY:i", "SUB_PART:i", "PACKED", "NULLABLE", "INDEX_TYPE", "COMMENT", "INDEX_COMMENT", "IS_VISIBLE")
		tables, err := r.tableList()
		if err != nil {
			return nil, err
		}
		for _, tb := range tables {
			add := func(name string, nonUnique int64, keys []string) {
				for i, k := range keys {
					t.virt = append(t.virt, []Value{"def", dbn, tb.Name, nonUnique, dbn, name, int64(i + 1), k, "A", nil, nil, nil, "", "BTREE", "", "", "YES"})
				}
			}
			if len(tb.PK) > 0 && !tb.inferred {
				add("PRIMARY", 0, tb.PK)
			}
			for _, u := range tb.Uniques {
				add(u[0], 0, u)
			}
			for _, ix := range tb.Indexes {
				add(ix.Name, 1, ix.Cols)
			}
		}
	case "key_column_usage":
		t.Columns = vcols("CONSTRAINT_CATALOG", "CONSTRAINT_SCHEMA", "CONSTRAINT_NAME", "TABLE_CATALOG", "TABLE_SCHEMA", "TABLE_NAME", "COLUMN_NAME", "ORDINAL_POSITION:i", "POSITION_IN_UNIQUE_CONSTRAINT:i", "REFERENCED_TABLE_SCHEMA", "REFERENCED_TABLE_NAME", "REFERENCED_COLUMN_NAME")
		tables, err := r.tableList()
		if err != nil {
			return nil, err
		}
		for _, tb := range tables {
			if tb.inferred {
				continue
			}
			for i, k := range tb.PK {
				t.virt = append(t.virt, []Value{"def", dbn, "PRIMARY", "def", dbn, tb.Name, k, int64(i + 1), nil, nil, nil, nil})
			}
		}
	case "processlist":
		t.Columns = vcols("ID:i", "USER", "HOST", "DB", "COMMAND", "TIME:i", "STATE", "INFO")
		t.virt = processRows()
	case "engines":
		t.Columns = vcols("ENGINE", "SUPPORT", "COMMENT", "TRANSACTIONS", "XA", "SAVEPOINTS")
		t.virt = [][]Value{{"InnoDB", "DEFAULT", "DuoDB storage", "YES", "NO", "NO"}}
	case "character_sets":
		t.Columns = vcols("CHARACTER_SET_NAME", "DEFAULT_COLLATE_NAME", "DESCRIPTION", "MAXLEN:i")
		t.virt = [][]Value{{"utf8mb4", "utf8mb4_general_ci", "UTF-8 Unicode", int64(4)}}
	case "collations":
		t.Columns = vcols("COLLATION_NAME", "CHARACTER_SET_NAME", "ID:i", "IS_DEFAULT", "IS_COMPILED", "SORTLEN:i", "PAD_ATTRIBUTE")
		t.virt = [][]Value{{"utf8mb4_general_ci", "utf8mb4", int64(45), "Yes", "Yes", int64(1), "PAD SPACE"}}
	default:
		// routines, triggers, events, views, table_constraints, ...: empty
		t.inferred = true
	}
	return t, nil
}

func intPrecision(typ string) int {
	switch typ {
	case "TINYINT":
		return 3
	case "SMALLINT":
		return 5
	case "MEDIUMINT":
		return 7
	case "INT":
		return 10
	}
	return 19
}
