package sql

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/ItsJeDevLucas/duodb/db"
)

// metaName is the collection metadata entry that holds a table definition
const metaName = "sql"

// Table is a SQL table definition, stored with its collection.
type Table struct {
	Name    string     `json:"-"`
	Columns []Column   `json:"columns"`
	PK      []string   `json:"pk,omitempty"`
	Uniques [][]string `json:"uniques,omitempty"`
	Indexes []IndexDef `json:"indexes,omitempty"`        // KEY / INDEX
	AutoInc int64      `json:"auto_increment,omitempty"` // next value
	RowID   int64      `json:"rowid,omitempty"`          // for tables without a primary key
	Comment string     `json:"comment,omitempty"`

	inferred bool      // built from documents, not CREATE TABLE
	virtual  bool      // information_schema, derived tables: rows below, no documents
	virt     [][]Value // rows of a virtual table
}

// Column is one column of a table.
type Column struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"` // upper case base type: INT, VARCHAR, DECIMAL, ...
	Len      int      `json:"len,omitempty"`
	Scale    int      `json:"scale,omitempty"`
	Unsigned bool     `json:"unsigned,omitempty"`
	NotNull  bool     `json:"not_null,omitempty"`
	Default  *string  `json:"default,omitempty"` // SQL literal text: 'x', 12, NULL, CURRENT_TIMESTAMP
	AutoInc  bool     `json:"auto_increment,omitempty"`
	OnUpdate bool     `json:"on_update_now,omitempty"`
	Enum     []string `json:"enum,omitempty"`
	Comment  string   `json:"comment,omitempty"`
}

func (t *Table) col(name string) (int, *Column) {
	for i := range t.Columns {
		if strings.EqualFold(t.Columns[i].Name, name) {
			return i, &t.Columns[i]
		}
	}
	return -1, nil
}

// TypeText is the column type as SHOW COLUMNS prints it.
func (c *Column) TypeText() string {
	t := strings.ToLower(c.Type)
	if t == "" {
		return "json" // a field of a plain collection: any JSON value
	}
	switch {
	case len(c.Enum) > 0:
		q := make([]string, len(c.Enum))
		for i, e := range c.Enum {
			q[i] = "'" + strings.ReplaceAll(e, "'", "''") + "'"
		}
		t += "(" + strings.Join(q, ",") + ")"
	case c.Type == "DECIMAL" || ((c.Type == "FLOAT" || c.Type == "DOUBLE") && c.Len > 0):
		t += fmt.Sprintf("(%d,%d)", c.Len, c.Scale)
	case c.Len > 0:
		t += fmt.Sprintf("(%d)", c.Len)
	}
	if c.Unsigned {
		t += " unsigned"
	}
	return t
}

func (c *Column) isInt() bool {
	switch c.Type {
	case "TINYINT", "SMALLINT", "MEDIUMINT", "INT", "BIGINT", "BOOLEAN", "YEAR":
		return true
	}
	return false
}

func (c *Column) isText() bool {
	switch c.Type {
	case "CHAR", "VARCHAR", "TINYTEXT", "TEXT", "MEDIUMTEXT", "LONGTEXT", "ENUM", "SET", "JSON":
		return true
	}
	return false
}

func (c *Column) isBinary() bool {
	switch c.Type {
	case "BINARY", "VARBINARY", "TINYBLOB", "BLOB", "MEDIUMBLOB", "LONGBLOB":
		return true
	}
	return false
}

func loadTable(tx *db.Tx, name string) (*Table, error) {
	raw := tx.CollectionMeta(name, metaName)
	if raw == nil {
		return nil, nil
	}
	var t Table
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, fmt.Errorf("table %s has a broken definition: %w", name, err)
	}
	t.Name = name
	return &t, nil
}

func saveTable(tx *db.Tx, t *Table) error {
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	if err := tx.SetCollectionMeta(t.Name, metaName, b); err != nil {
		return err
	}
	return syncIndexes(tx, t)
}

// SaveTable stores a table definition for a collection. The importer uses it
// so tables copied from MySQL keep their column types and order.
func SaveTable(tx *db.Tx, coll string, t *Table) error {
	t.Name = coll
	return saveTable(tx, t)
}

// inferTable builds a definition from the documents of a collection that was
// never created with CREATE TABLE. _id comes first, then the other fields A-Z
func inferTable(tx *db.Tx, name string) *Table {
	seen := map[string]bool{}
	var names []string
	n := 0
	_ = tx.ScanDocs(name, func(_ string, d db.Document) bool {
		for k := range d {
			if !seen[k] && k != "_id" {
				seen[k] = true
				names = append(names, k)
			}
		}
		n++
		return n < 1000
	})
	sort.Strings(names)
	t := &Table{Name: name, inferred: true, PK: []string{"_id"}}
	t.Columns = append(t.Columns, Column{Name: "_id", Type: "VARCHAR", Len: 64, NotNull: true})
	for _, k := range names {
		t.Columns = append(t.Columns, Column{Name: k, Type: ""})
	}
	return t
}

// getTable loads a table, inferring one for plain collections. It returns
// ErrNoTable if the collection does not exist
func getTable(tx *db.Tx, name string) (*Table, error) {
	t, err := loadTable(tx, name)
	if err != nil || t != nil {
		return t, err
	}
	if !tx.HasCollection(name) {
		return nil, errNoTable(name)
	}
	return inferTable(tx, name), nil
}

// resolveName finds the collection for a table name, ignoring case like MySQL on
// Windows, and strips a database prefix (db.table)
func resolveName(tx *db.Tx, name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		name = name[i+1:]
	}
	if tx.HasCollection(name) {
		return name
	}
	for _, c := range tx.CollectionsTx() {
		if strings.EqualFold(c, name) {
			return c
		}
	}
	return name
}

// ParseCreateTable parses a CREATE TABLE statement, such as the output of
// SHOW CREATE TABLE on MySQL or MariaDB.
func ParseCreateTable(ddl string) (*Table, error) {
	stmts, _, err := Parse(ddl)
	if err != nil {
		return nil, err
	}
	ct, ok := stmts[0].(*CreateTable)
	if !ok || ct.Like != "" {
		return nil, fmt.Errorf("not a CREATE TABLE statement")
	}
	if err := validateTable(ct.Table); err != nil {
		return nil, err
	}
	return ct.Table, nil
}

// RowDocument converts a row read from another database into the document
// DuoDB stores for table t, and returns its id ("" when t has no primary
// key). Values are converted to the column types the way INSERT does; a
// value that does not fit is kept as it is.
func RowDocument(t *Table, row map[string]any) (string, map[string]any, error) {
	vals := make([]Value, len(t.Columns))
	doc := make(map[string]any, len(row))
	for k, v := range row {
		doc[k] = v
	}
	for i := range t.Columns {
		c := &t.Columns[i]
		raw, present := row[c.Name]
		if !present || raw == nil {
			delete(doc, c.Name)
			continue
		}
		var v Value
		switch x := raw.(type) {
		case []byte:
			v = x
		case map[string]any, []any:
			v = jsonText(x)
		default:
			v = NormalizeValue(x)
		}
		if cv, err := coerceWrite(v, c); err == nil {
			v = cv
		}
		vals[i] = v
		doc[c.Name] = toDoc(v, c)
	}
	if len(t.PK) == 0 {
		return "", doc, nil
	}
	id, err := docID(t, vals)
	return id, doc, err
}
