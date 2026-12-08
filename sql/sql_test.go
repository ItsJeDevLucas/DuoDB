package sql

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/ItsJeDevLucas/duodb/db"
)

func newSess(t *testing.T) *Session {
	t.Helper()
	d, err := db.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	s := NewSession(d, "root")
	t.Cleanup(s.Close)
	return s
}

func exec(t *testing.T, s *Session, q string, args ...Value) *Result {
	t.Helper()
	res, err := s.Exec(q, args)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return res[len(res)-1]
}

func rowsText(r *Result) string {
	var lines []string
	for _, row := range r.Rows {
		var parts []string
		for _, v := range row {
			if v == nil {
				parts = append(parts, "NULL")
			} else {
				parts = append(parts, toText(v))
			}
		}
		lines = append(lines, strings.Join(parts, "|"))
	}
	return strings.Join(lines, "\n")
}

func expect(t *testing.T, s *Session, q string, want string, args ...Value) {
	t.Helper()
	got := rowsText(exec(t, s, q, args...))
	if got != want {
		t.Errorf("%s\n got: %q\nwant: %q", q, got, want)
	}
}

const esxUsers = "CREATE TABLE IF NOT EXISTS `users` (\n" +
	"  `identifier` VARCHAR(60) NOT NULL,\n" +
	"  `accounts` LONGTEXT NULL DEFAULT NULL,\n" +
	"  `group` VARCHAR(50) NULL DEFAULT 'user',\n" +
	"  `inventory` LONGTEXT NULL DEFAULT NULL,\n" +
	"  `job` VARCHAR(20) NULL DEFAULT 'unemployed',\n" +
	"  `job_grade` INT NULL DEFAULT 0,\n" +
	"  `position` longtext NULL DEFAULT NULL,\n" +
	"  `firstname` VARCHAR(16) NULL DEFAULT NULL,\n" +
	"  `dateofbirth` VARCHAR(10) NULL DEFAULT NULL,\n" +
	"  `sex` VARCHAR(1) NULL DEFAULT NULL,\n" +
	"  `height` INT NULL DEFAULT NULL,\n" +
	"  `skin` LONGTEXT NULL DEFAULT NULL,\n" +
	"  `is_dead` TINYINT(1) NULL DEFAULT 0,\n" +
	"  `id` int(11) NOT NULL AUTO_INCREMENT,\n" +
	"  `disabled` TINYINT(1) NULL DEFAULT 0,\n" +
	"  `last_seen` TIMESTAMP NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,\n" +
	"  `phone_number` VARCHAR(20) DEFAULT NULL,\n" +
	"  PRIMARY KEY (`identifier`),\n" +
	"  UNIQUE KEY `id` (`id`)\n" +
	") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;"

func TestESXFlow(t *testing.T) {
	s := newSess(t)
	exec(t, s, "SET TRANSACTION ISOLATION LEVEL READ COMMITTED")
	expect(t, s, "SELECT VERSION() as version", ServerVersion)
	exec(t, s, esxUsers)
	exec(t, s, esxUsers) // IF NOT EXISTS
	r := exec(t, s, "INSERT INTO `users` SET `accounts` = ?, `identifier` = ?, `group` = ?", `{"bank":50200,"money":0}`, "char1:abc", "admin")
	if r.Affected != 1 || r.InsertID != 1 {
		t.Fatalf("insert: %+v", r)
	}
	exec(t, s, "INSERT INTO users (identifier, firstname) VALUES (?, ?), (?, ?)", "char1:def", "Bob", "CHAR1:GHI", "Al")
	expect(t, s, "SELECT `identifier`, `id`, `group`, job, job_grade, is_dead FROM users ORDER BY id",
		"char1:abc|1|admin|unemployed|0|0\nchar1:def|2|user|unemployed|0|0\nCHAR1:GHI|3|user|unemployed|0|0")
	expect(t, s, "SELECT accounts FROM users WHERE identifier = ?", `{"bank":50200,"money":0}`, "char1:abc")
	expect(t, s, "SELECT firstname FROM users WHERE identifier = ?", "Al", "char1:ghi") // case-insensitive key
	_, err := s.Exec("INSERT INTO users (identifier) VALUES ('char1:ABC')", nil)
	if code, _, _ := ErrorCode(err); code != 1062 {
		t.Fatalf("want duplicate, got %v", err)
	}
	r = exec(t, s, "UPDATE users SET job = ?, job_grade = ? WHERE identifier = ?", "police", 3, "char1:def")
	if r.Affected != 1 || r.Matched != 1 {
		t.Fatalf("update: %+v", r)
	}
	r = exec(t, s, "UPDATE users SET job = ? WHERE identifier = ?", "police", "char1:def")
	if r.Affected != 0 || r.Matched != 1 {
		t.Fatalf("no-op update: %+v", r)
	}
	expect(t, s, "SELECT job, job_grade FROM users WHERE identifier = 'char1:def'", "police|3")
	expect(t, s, "SELECT COUNT(*) FROM users", "3")
	expect(t, s, "SELECT COUNT(*) AS n, job FROM users GROUP BY job ORDER BY n DESC", "2|unemployed\n1|police")
	expect(t, s, "SELECT JSON_EXTRACT(accounts, '$.bank') FROM users WHERE accounts IS NOT NULL", "50200")
	r = exec(t, s, "DELETE FROM users WHERE identifier LIKE 'CHAR1:G%'")
	if r.Affected != 1 {
		t.Fatalf("delete: %+v", r)
	}
	expect(t, s, "SELECT COUNT(*) FROM users WHERE `group` = 'USER'", "1")
}

func TestAutoIncrementAndOnDuplicate(t *testing.T) {
	s := newSess(t)
	exec(t, s, "CREATE TABLE owned_vehicles (id INT AUTO_INCREMENT PRIMARY KEY, owner VARCHAR(60), plate VARCHAR(12) NOT NULL, vehicle LONGTEXT, stored TINYINT(1) NOT NULL DEFAULT 0, UNIQUE KEY plate (plate))")
	r := exec(t, s, "INSERT INTO owned_vehicles (owner, plate, vehicle) VALUES (?, ?, ?)", "a", "ABC 123", `{"model":1}`)
	if r.InsertID != 1 || s.LastInsertID != 1 {
		t.Fatalf("insert id: %+v", r)
	}
	r = exec(t, s, "INSERT INTO owned_vehicles (owner, plate) VALUES ('b','X1'),('c','X2')")
	if r.InsertID != 2 || r.Affected != 2 {
		t.Fatalf("multi insert: %+v", r)
	}
	expect(t, s, "SELECT LAST_INSERT_ID()", "2")
	r = exec(t, s, "INSERT INTO owned_vehicles (owner, plate) VALUES ('z','abc 123') ON DUPLICATE KEY UPDATE owner = VALUES(owner), stored = 1")
	if r.Affected != 2 {
		t.Fatalf("on dup: %+v", r)
	}
	expect(t, s, "SELECT id, owner, stored FROM owned_vehicles WHERE plate = 'ABC 123'", "1|z|1")
	expect(t, s, "SELECT id FROM owned_vehicles WHERE id IN (2, 3) ORDER BY id DESC", "3\n2")
	exec(t, s, "INSERT IGNORE INTO owned_vehicles (owner, plate) VALUES ('q','X1')")
	exec(t, s, "REPLACE INTO owned_vehicles (id, owner, plate) VALUES (2, 'r', 'X9')")
	expect(t, s, "SELECT id, owner, plate FROM owned_vehicles ORDER BY 1", "1|z|ABC 123\n2|r|X9\n3|c|X2")
	exec(t, s, "INSERT INTO owned_vehicles (owner, plate) VALUES ('n','N1')")
	expect(t, s, "SELECT MAX(id) FROM owned_vehicles", "6") // like InnoDB, the duplicate attempts used up 4 and 5
	expect(t, s, "SHOW CREATE TABLE owned_vehicles", "owned_vehicles|CREATE TABLE `owned_vehicles` (\n"+
		"  `id` int NOT NULL AUTO_INCREMENT,\n  `owner` varchar(60) DEFAULT NULL,\n  `plate` varchar(12) NOT NULL,\n"+
		"  `vehicle` longtext,\n  `stored` tinyint(1) NOT NULL DEFAULT 0,\n  PRIMARY KEY (`id`),\n  UNIQUE KEY `plate` (`plate`)\n"+
		") ENGINE=InnoDB AUTO_INCREMENT=7 DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci")
}

func TestJoinsAndSubqueries(t *testing.T) {
	s := newSess(t)
	exec(t, s, "CREATE TABLE jobs (name VARCHAR(50) PRIMARY KEY, label VARCHAR(50))")
	exec(t, s, "CREATE TABLE job_grades (id INT AUTO_INCREMENT PRIMARY KEY, job_name VARCHAR(50), grade INT, salary INT)")
	exec(t, s, "INSERT INTO jobs VALUES ('police','LSPD'),('ambulance','EMS'),('unemployed','Unemployed')")
	exec(t, s, "INSERT INTO job_grades (job_name, grade, salary) VALUES ('police',0,20),('police',1,40),('ambulance',0,30)")
	expect(t, s, "SELECT j.label, g.grade, g.salary FROM jobs j JOIN job_grades g ON g.job_name = j.name ORDER BY j.label, g.grade",
		"EMS|0|30\nLSPD|0|20\nLSPD|1|40")
	expect(t, s, "SELECT j.name, COUNT(g.id) c FROM jobs j LEFT JOIN job_grades g ON g.job_name = j.name GROUP BY j.name ORDER BY c DESC, j.name",
		"police|2\nambulance|1\nunemployed|0")
	expect(t, s, "SELECT name FROM jobs WHERE name NOT IN (SELECT job_name FROM job_grades)", "unemployed")
	expect(t, s, "SELECT name, (SELECT MAX(salary) FROM job_grades g WHERE g.job_name = jobs.name) FROM jobs ORDER BY name",
		"ambulance|30\npolice|40\nunemployed|NULL")
	expect(t, s, "SELECT SUM(salary), AVG(salary) FROM job_grades", "90|30.0000")
	expect(t, s, "SELECT job_name FROM job_grades UNION SELECT name FROM jobs ORDER BY 1", "ambulance\npolice\nunemployed")
	expect(t, s, "SELECT DISTINCT job_name FROM job_grades ORDER BY job_name LIMIT 1 OFFSET 1", "police")
	expect(t, s, "SELECT * FROM (SELECT job_name, SUM(salary) total FROM job_grades GROUP BY job_name) x WHERE total > 35", "police|60")
}

func TestTransactions(t *testing.T) {
	s := newSess(t)
	exec(t, s, "CREATE TABLE t (id INT PRIMARY KEY, v INT)")
	exec(t, s, "START TRANSACTION")
	exec(t, s, "INSERT INTO t VALUES (1, 1)")
	exec(t, s, "ROLLBACK")
	expect(t, s, "SELECT COUNT(*) FROM t", "0")
	exec(t, s, "BEGIN")
	exec(t, s, "INSERT INTO t VALUES (1, 1)")
	exec(t, s, "UPDATE t SET v = v + 1 WHERE id = 1")
	exec(t, s, "COMMIT")
	expect(t, s, "SELECT v FROM t", "2")
	// multiple statements in one query
	res, err := s.Exec("INSERT INTO t VALUES (2, 5); SELECT SUM(v) FROM t", nil)
	if err != nil || len(res) != 2 || rowsText(res[1]) != "7" {
		t.Fatalf("multi: %v %v", res, err)
	}
}

func TestPlainCollection(t *testing.T) {
	s := newSess(t)
	if err := s.store.Update(func(tx *db.Tx) error {
		_, err := tx.Insert("players", db.Document{"_id": "p1", "name": "Ann", "money": 10, "meta": map[string]any{"a": 1}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	expect(t, s, "SELECT _id, name, money, meta FROM players", `p1|Ann|10|{"a":1}`)
	exec(t, s, "INSERT INTO players (name, level) VALUES ('Bo', 3)")
	expect(t, s, "SELECT name, level FROM players ORDER BY name", "Ann|NULL\nBo|3")
	exec(t, s, "UPDATE players SET money = money + 5 WHERE _id = 'p1'")
	expect(t, s, "SELECT money FROM players WHERE _id = 'p1'", "15")
	expect(t, s, "SHOW TABLES", "players")
	expect(t, s, "SELECT TABLE_NAME FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() OR DATABASE() IS NULL", "players")
}

func TestErrors(t *testing.T) {
	s := newSess(t)
	for q, code := range map[string]uint16{
		"SELECT * FROM nope":              1146,
		"SELEC 1":                         1064,
		"SELECT nope FROM (SELECT 1 a) x": 1054,
	} {
		_, err := s.Exec(q, nil)
		if c, _, _ := ErrorCode(err); c != code {
			t.Errorf("%s: want %d, got %v (%d)", q, code, err, c)
		}
	}
}

func TestParseMariaDBDump(t *testing.T) {
	ddl := "CREATE TABLE `owned_vehicles` (\n" +
		"  `owner` varchar(60) DEFAULT NULL,\n" +
		"  `plate` varchar(12) NOT NULL,\n" +
		"  `vehicle` longtext DEFAULT NULL,\n" +
		"  `type` varchar(20) NOT NULL DEFAULT 'car',\n" +
		"  `job` varchar(20) DEFAULT NULL,\n" +
		"  `stored` tinyint(4) NOT NULL DEFAULT 0,\n" +
		"  `parking` varchar(60) DEFAULT NULL,\n" +
		"  `meta` longtext CHARACTER SET utf8mb4 COLLATE utf8mb4_bin DEFAULT NULL CHECK (json_valid(`meta`)),\n" +
		"  `created` datetime NOT NULL DEFAULT current_timestamp() ON UPDATE current_timestamp(),\n" +
		"  `id` int(10) unsigned NOT NULL AUTO_INCREMENT,\n" +
		"  `price` decimal(12,2) DEFAULT 0.00,\n" +
		"  PRIMARY KEY (`plate`),\n" +
		"  UNIQUE KEY `id` (`id`),\n" +
		"  KEY `owner` (`owner`) USING BTREE,\n" +
		"  CONSTRAINT `fk_owner` FOREIGN KEY (`owner`) REFERENCES `users` (`identifier`) ON DELETE CASCADE ON UPDATE NO ACTION\n" +
		") ENGINE=InnoDB AUTO_INCREMENT=42 DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci COMMENT='cars'"
	tb, err := ParseCreateTable(ddl)
	if err != nil {
		t.Fatal(err)
	}
	if tb.AutoInc != 42 || len(tb.Columns) != 11 || tb.PK[0] != "plate" || len(tb.Uniques) != 1 || tb.Comment != "cars" {
		t.Fatalf("%+v", tb)
	}
	_, c := tb.col("created")
	if c.Type != "DATETIME" || !c.OnUpdate || *c.Default != "CURRENT_TIMESTAMP" {
		t.Fatalf("created: %+v", c)
	}
	_, c = tb.col("id")
	if !c.Unsigned || !c.AutoInc {
		t.Fatalf("id: %+v", c)
	}
	id, doc, err := RowDocument(tb, map[string]any{"plate": "AbC 1 ", "id": json.Number("7"), "stored": json.Number("1"), "price": json.Number("3.5"), "meta": `{"x":1}`, "type": "car"})
	if err != nil {
		t.Fatal(err)
	}
	if id != "abc 1" || doc["plate"] != "AbC 1 " || doc["price"] != json.Number("3.50") {
		t.Fatalf("%q %#v", id, doc)
	}
}
