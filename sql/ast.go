package sql

// expressions

// Expr is any SQL expression.
type Expr interface{ expr() }

type (
	Lit   struct{ V Value }
	Param struct{ N int } // 0-based position of a ?
	Col   struct{ Table, Name string }
	Var   struct{ Name string } // @@version, @x
	Unary struct {
		Op string // "-", "NOT", "~", "+"
		X  Expr
	}
	Binary struct {
		Op   string // + - * / % DIV = <> < <= > >= <=> AND OR XOR
		L, R Expr
	}
	Func struct {
		Name     string // upper case
		Args     []Expr
		Star     bool // COUNT(*)
		Distinct bool
	}
	InExpr struct {
		X    Expr
		List []Expr
		Sub  *Select
		Not  bool
	}
	Between struct {
		X, Lo, Hi Expr
		Not       bool
	}
	IsNull struct {
		X   Expr
		Not bool
	}
	Like struct {
		X, Pat Expr
		Not    bool
	}
	Case struct {
		Operand Expr // nil for CASE WHEN cond
		Whens   []When
		Else    Expr
	}
	SubQuery struct{ Sel *Select }
	Exists   struct {
		Sel *Select
		Not bool
	}
	// Default is DEFAULT in VALUES or SET, meaning the column's default.
	Default struct{}
	// ValuesRef is VALUES(col) inside ON DUPLICATE KEY UPDATE.
	ValuesRef struct{ Name string }
)

// When is one WHEN ... THEN ... branch.
type When struct{ Cond, Then Expr }

func (*Lit) expr()       {}
func (*Param) expr()     {}
func (*Col) expr()       {}
func (*Var) expr()       {}
func (*Unary) expr()     {}
func (*Binary) expr()    {}
func (*Func) expr()      {}
func (*InExpr) expr()    {}
func (*Between) expr()   {}
func (*IsNull) expr()    {}
func (*Like) expr()      {}
func (*Case) expr()      {}
func (*SubQuery) expr()  {}
func (*Exists) expr()    {}
func (*Default) expr()   {}
func (*ValuesRef) expr() {}

// statements

// Stmt is any SQL statement.
type Stmt interface{ stmt() }

// SelectItem is one entry in the SELECT list.
type SelectItem struct {
	Expr      Expr
	Alias     string
	Star      bool   // * or t.*
	StarTable string // the t in t.*
	Text      string // the expression as written, used as the column name
}

// TableRef is one table in FROM, with how it joins to the ones before it.
type TableRef struct {
	Name  string
	Alias string
	Join  string // "", "INNER", "LEFT", "RIGHT", "CROSS"
	On    Expr
	Using []string
	Sub   *Select // derived table: (SELECT ...) AS x
}

// OrderItem is one ORDER BY term.
type OrderItem struct {
	Expr Expr
	Desc bool
}

// Assign is col = expr in SET or ON DUPLICATE KEY UPDATE.
type Assign struct {
	Col  string
	Expr Expr
}

type Select struct {
	Distinct bool
	Items    []SelectItem
	From     []TableRef
	Where    Expr
	GroupBy  []Expr
	Having   Expr
	OrderBy  []OrderItem
	Limit    Expr
	Offset   Expr
	Union    *Select // UNION [ALL] next
	UnionAll bool
}

type Insert struct {
	Table   string
	Cols    []string
	Rows    [][]Expr
	Select  *Select
	Ignore  bool
	Replace bool
	OnDup   []Assign
	Alias   string // VALUES (...) AS new
}

type Update struct {
	Table   string
	Alias   string
	Set     []Assign
	Where   Expr
	OrderBy []OrderItem
	Limit   Expr
}

type Delete struct {
	Table   string
	Where   Expr
	OrderBy []OrderItem
	Limit   Expr
}

type CreateTable struct {
	Table       *Table
	IfNotExists bool
	Like        string // CREATE TABLE a LIKE b
}

type DropTable struct {
	Names    []string
	IfExists bool
}

type Truncate struct{ Table string }

// AlterAction is one change in ALTER TABLE.
type AlterAction struct {
	Kind   string // ADD, DROP, MODIFY, CHANGE, RENAME, ADDPK, DROPPK, ADDUNIQUE, ADDINDEX, DROPINDEX, RENAMEINDEX, AUTOINC, IGNORE
	Col    *Column
	Name   string // column dropped or changed, or new table name
	After  string
	First  bool
	Keys   []string
	IfNot  bool
	IfExis bool
	Value  int64
}

type AlterTable struct {
	Table   string
	Actions []AlterAction
}

type Show struct {
	What  string // TABLES, DATABASES, COLUMNS, VARIABLES, STATUS, WARNINGS, ERRORS, CREATE TABLE, INDEX, TABLE STATUS, ENGINES, COLLATION, CHARSET, PROCESSLIST
	Table string
	Like  string
	Full  bool
	Where Expr
}

type SetStmt struct{ Vars []Assign } // SET @x = 1, autocommit = 0, NAMES utf8mb4 ...

type Use struct{ DB string }

type TxStmt struct{ Kind string } // BEGIN, COMMIT, ROLLBACK

type CreateIndex struct {
	Name, Table string
	Cols        []string
	Unique      bool
	IfNotExists bool
}

type DropIndex struct{ Name, Table string }

// Noop is a statement DuoDB accepts and ignores, like LOCK TABLES or CREATE INDEX.
type Noop struct{ What string }

type CreateDatabase struct {
	Name        string
	IfNotExists bool
}

type DropDatabase struct {
	Name     string
	IfExists bool
}

func (*Select) stmt()         {}
func (*Insert) stmt()         {}
func (*Update) stmt()         {}
func (*Delete) stmt()         {}
func (*CreateTable) stmt()    {}
func (*DropTable) stmt()      {}
func (*Truncate) stmt()       {}
func (*AlterTable) stmt()     {}
func (*Show) stmt()           {}
func (*SetStmt) stmt()        {}
func (*Use) stmt()            {}
func (*TxStmt) stmt()         {}
func (*Noop) stmt()           {}
func (*CreateDatabase) stmt() {}
func (*DropDatabase) stmt()   {}
func (*CreateIndex) stmt()    {}
func (*DropIndex) stmt()      {}
