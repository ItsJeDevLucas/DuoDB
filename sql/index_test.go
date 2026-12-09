package sql

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/ItsJeDevLucas/duodb/db"
)

var indexQueries = []string{
	"SELECT id FROM p WHERE job = 'police' ORDER BY id",
	"SELECT id FROM p WHERE job = 'POLICE ' ORDER BY id",
	"SELECT id FROM p WHERE job IN ('police', 'Mechanic', NULL) ORDER BY id",
	"SELECT id FROM p WHERE job = NULL",
	"SELECT id FROM p WHERE job IS NULL ORDER BY id",
	"SELECT id FROM p WHERE money > 5000 ORDER BY id",
	"SELECT id FROM p WHERE money >= 5000 AND money < 7000.5 ORDER BY id",
	"SELECT id FROM p WHERE money BETWEEN 100 AND 900 ORDER BY id",
	"SELECT id FROM p WHERE money = '500' ORDER BY id",
	"SELECT id FROM p WHERE money < 0 ORDER BY id",
	"SELECT id FROM p WHERE money > 1.5 AND money < 2 ORDER BY id",
	"SELECT id FROM p WHERE job = 'police' AND grade = 2 ORDER BY id",
	"SELECT id FROM p WHERE job = 'police' AND grade > 1 ORDER BY id",
	"SELECT id FROM p WHERE job = 'police' AND grade IN (0, 3) ORDER BY id",
	"SELECT id FROM p WHERE grade = 2 ORDER BY id",
	"SELECT id FROM p WHERE name > 'm' ORDER BY id",
	"SELECT id FROM p WHERE name <= 'B' ORDER BY id",
	"SELECT id FROM p WHERE name = 5 ORDER BY id",
	"SELECT id FROM p WHERE created >= '2026-03-01' ORDER BY id",
	"SELECT id FROM p WHERE created = '2026-01-05' ORDER BY id",
	"SELECT id FROM p WHERE created < '2026-02-01 12:00:00' AND job = 'ambulance' ORDER BY id",
	"SELECT COUNT(*) FROM p WHERE job = 'mechanic'",
	"SELECT job, COUNT(*) FROM p WHERE money > 2000 GROUP BY job ORDER BY job",
	"SELECT p.id, v.plate FROM p JOIN v ON v.owner = p.ident WHERE p.job = 'police' ORDER BY p.id, v.plate",
	"SELECT p.id, v.plate FROM p LEFT JOIN v ON v.owner = p.ident ORDER BY p.id, v.plate",
	"SELECT p.id, v.plate FROM p LEFT JOIN v ON p.ident = v.owner AND v.plate > 'M' ORDER BY p.id, v.plate",
	"SELECT p.id, v.plate FROM v RIGHT JOIN p ON v.owner = p.ident WHERE p.money > 9000 ORDER BY p.id, v.plate",
	"SELECT p.id, v.plate FROM p, v WHERE v.owner = p.ident AND v.plate = 'ab12' ORDER BY p.id",
	"SELECT p.id FROM p WHERE p.ident IN (SELECT owner FROM v WHERE plate < 'C') ORDER BY p.id",
}

func setupIndexData(t *testing.T, s *Session, rng *rand.Rand) {
	exec(t, s, "CREATE TABLE p (id INT PRIMARY KEY AUTO_INCREMENT, ident VARCHAR(60), name VARCHAR(50), job VARCHAR(20), grade INT, money DECIMAL(10,2), created DATETIME)")
	exec(t, s, "CREATE TABLE v (plate VARCHAR(12) PRIMARY KEY, owner VARCHAR(60), stored TINYINT(1))")
	jobs := []string{"police", "Police", "ambulance", "mechanic", "unemployed"}
	names := []string{"anna", "Bob", "chris", "Dana", "eve", "Mila", "noah", "zoe", "Émile", "5"}
	for i := 0; i < 300; i++ {
		job := "NULL"
		if rng.Intn(10) > 0 {
			job = "'" + jobs[rng.Intn(len(jobs))] + "'"
		}
		money := fmt.Sprintf("%d.%02d", rng.Intn(10000)-500, rng.Intn(100))
		if rng.Intn(20) == 0 {
			money = "NULL"
		}
		created := fmt.Sprintf("'2026-%02d-%02d %02d:00:00'", 1+rng.Intn(4), 1+rng.Intn(28), rng.Intn(24))
		if i%50 == 0 {
			created = "'2026-01-05'"
		}
		exec(t, s, fmt.Sprintf("INSERT INTO p (ident, name, job, grade, money, created) VALUES ('char:%d', '%s', %s, %d, %s, %s)",
			i, names[rng.Intn(len(names))], job, rng.Intn(4), money, created))
	}
	letters := "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	for i := 0; i < 200; i++ {
		plate := fmt.Sprintf("%c%c%d", letters[rng.Intn(26)], letters[rng.Intn(26)], rng.Intn(100))
		if i == 0 {
			plate = "AB12"
		}
		exec(t, s, fmt.Sprintf("INSERT IGNORE INTO v VALUES ('%s', 'char:%d', %d)", plate, rng.Intn(320), rng.Intn(2)))
	}
}

func runAll(t *testing.T, s *Session) []string {
	var out []string
	for _, q := range indexQueries {
		out = append(out, rowsText(exec(t, s, q)))
	}
	return out
}

// Every query gives the same rows with and without indexes.
func TestIndexesGiveSameResults(t *testing.T) {
	s := newSess(t)
	setupIndexData(t, s, rand.New(rand.NewSource(7)))
	before := runAll(t, s)
	exec(t, s, "CREATE INDEX job_grade ON p (job, grade)")
	exec(t, s, "ALTER TABLE p ADD INDEX (money), ADD KEY created (created), ADD INDEX nm (name), ADD UNIQUE KEY (ident)")
	exec(t, s, "CREATE INDEX grade ON p (grade)")
	exec(t, s, "CREATE INDEX owner ON v (owner)")
	after := runAll(t, s)
	for i := range indexQueries {
		if before[i] != after[i] {
			t.Errorf("%s\nwithout index: %q\n   with index: %q", indexQueries[i], before[i], after[i])
		}
	}
	n := 0
	s.store.View(func(tx *db.Tx) error {
		ids, err := tx.IndexScan("p", "key:job_grade", []any{"police"}, nil, nil)
		n = len(ids)
		return err
	})
	if n == 0 {
		t.Fatal("index has no entries")
	}
	// writes keep indexes right
	exec(t, s, "UPDATE p SET job = 'police', grade = 3 WHERE id < 20")
	exec(t, s, "DELETE FROM p WHERE money < 0")
	exec(t, s, "UPDATE v SET owner = 'char:1' WHERE plate < 'D'")
	withIdx := runAll(t, s)
	for _, name := range []string{"job_grade", "money", "created", "nm", "ident", "grade"} {
		exec(t, s, "DROP INDEX "+name+" ON p")
	}
	exec(t, s, "ALTER TABLE v DROP INDEX owner")
	noIdx := runAll(t, s)
	for i := range indexQueries {
		if withIdx[i] != noIdx[i] {
			t.Errorf("after writes: %s\n   with index: %q\nwithout index: %q", indexQueries[i], withIdx[i], noIdx[i])
		}
	}
	if got := rowsText(exec(t, s, "SHOW INDEX FROM p")); !strings.HasPrefix(got, "p|0|PRIMARY") || strings.Count(got, "\n") != 0 {
		t.Fatalf("indexes left: %s", got)
	}
}

func TestIndexDDL(t *testing.T) {
	s := newSess(t)
	exec(t, s, "CREATE TABLE owned_vehicles (owner VARCHAR(60), plate VARCHAR(12) NOT NULL, vehicle LONGTEXT, PRIMARY KEY (plate), KEY `owner` (`owner`), INDEX idx_vehicle (vehicle(20)))")
	expect(t, s, "SELECT INDEX_NAME, NON_UNIQUE, COLUMN_NAME FROM information_schema.statistics WHERE TABLE_NAME = 'owned_vehicles' ORDER BY INDEX_NAME",
		"idx_vehicle|1|vehicle\nowner|1|owner\nPRIMARY|0|plate")
	got := rowsText(exec(t, s, "SHOW CREATE TABLE owned_vehicles"))
	if !strings.Contains(got, "KEY `owner` (`owner`)") || !strings.Contains(got, "KEY `idx_vehicle` (`vehicle`)") {
		t.Fatalf("SHOW CREATE TABLE: %s", got)
	}
	if _, err := s.Exec("CREATE INDEX owner ON owned_vehicles (plate)", nil); err == nil || !strings.Contains(err.Error(), "Duplicate key name") {
		t.Fatalf("duplicate index name: %v", err)
	}
	exec(t, s, "CREATE INDEX IF NOT EXISTS owner ON owned_vehicles (plate)")
	exec(t, s, "ALTER TABLE owned_vehicles RENAME INDEX owner TO by_owner")
	exec(t, s, "ALTER TABLE owned_vehicles CHANGE owner citizen VARCHAR(60)")
	expect(t, s, "SELECT INDEX_NAME, COLUMN_NAME FROM information_schema.statistics WHERE TABLE_NAME = 'owned_vehicles' AND NON_UNIQUE = 1 ORDER BY INDEX_NAME",
		"by_owner|citizen\nidx_vehicle|vehicle")
	exec(t, s, "INSERT INTO owned_vehicles VALUES ('char1:abc', 'XYZ 123', '{}'), ('char1:abc', 'ABC 999', '{}')")
	expect(t, s, "SELECT plate FROM owned_vehicles WHERE citizen = 'CHAR1:ABC' ORDER BY plate", "ABC 999\nXYZ 123")
	exec(t, s, "ALTER TABLE owned_vehicles DROP COLUMN citizen")
	expect(t, s, "SELECT COUNT(*) FROM information_schema.statistics WHERE TABLE_NAME = 'owned_vehicles'", "2")
	exec(t, s, "DROP INDEX does_not_exist ON owned_vehicles") // keys from before v0.4 are unknown: no error
	exec(t, s, "CREATE TABLE copy LIKE owned_vehicles")
	expect(t, s, "SELECT COUNT(*) FROM information_schema.statistics WHERE TABLE_NAME = 'copy'", "2")
}

func TestUniqueThroughIndex(t *testing.T) {
	s := newSess(t)
	exec(t, s, "CREATE TABLE u (id INT PRIMARY KEY AUTO_INCREMENT, email VARCHAR(100), UNIQUE KEY (email))")
	for i := 0; i < 2000; i++ {
		exec(t, s, fmt.Sprintf("INSERT INTO u (email) VALUES ('user%d@x.nl')", i))
	}
	if _, err := s.Exec("INSERT INTO u (email) VALUES ('USER5@x.nl ')", nil); err == nil || !strings.Contains(err.Error(), "Duplicate entry") {
		t.Fatalf("case-insensitive duplicate: %v", err)
	}
	exec(t, s, "INSERT INTO u (email) VALUES ('user5@x.nl') ON DUPLICATE KEY UPDATE email = 'moved@x.nl'")
	expect(t, s, "SELECT id FROM u WHERE email = 'moved@x.nl'", "6")
	exec(t, s, "BEGIN")
	exec(t, s, "INSERT INTO u (email) VALUES ('new@x.nl')")
	if _, err := s.Exec("INSERT INTO u (email) VALUES ('NEW@x.nl')", nil); err == nil {
		t.Fatal("duplicate inside a transaction was accepted")
	}
	exec(t, s, "ROLLBACK")
	exec(t, s, "INSERT INTO u (email) VALUES ('new@x.nl')")
	exec(t, s, "UPDATE u SET email = NULL WHERE id < 3")
	expect(t, s, "SELECT COUNT(*) FROM u WHERE email IS NULL", "2")
}
