package sql

import "testing"

// Queries that HeidiSQL, DBeaver, the mysql CLI and oxmysql send.
func TestToolQueries(t *testing.T) {
	s := newSess(t)
	s.DB = "es_extended"
	exec(t, s, "CREATE TABLE `items` (`name` VARCHAR(50) NOT NULL, `label` VARCHAR(50) NOT NULL, `weight` INT NOT NULL DEFAULT 1, PRIMARY KEY (`name`))")
	exec(t, s, "INSERT INTO items VALUES ('bread','Bread',1),('water','Water',1)")
	for _, q := range []string{
		"SET NAMES utf8mb4",
		"SET NAMES 'utf8mb4' COLLATE 'utf8mb4_general_ci'",
		"SET autocommit=1",
		"SET SESSION sql_mode = 'NO_ENGINE_SUBSTITUTION'",
		"SELECT @@SESSION.sql_mode",
		"SELECT @@version_comment LIMIT 1",
		"SELECT @@max_allowed_packet, @@character_set_client, @@collation_connection, @@time_zone",
		"select @@session.transaction_isolation",
		"SELECT CONNECTION_ID()",
		"SELECT CURRENT_USER()",
		"SHOW VARIABLES LIKE 'lower_case_%'",
		"SHOW VARIABLES WHERE Variable_name IN ('version', 'version_comment')",
		"SHOW /*!50002 GLOBAL */ STATUS",
		"SHOW DATABASES",
		"SHOW ENGINES",
		"SHOW COLLATION",
		"SHOW CHARSET",
		"SHOW WARNINGS",
		"SHOW PROCESSLIST",
		"SHOW FULL PROCESSLIST",
		"USE `es_extended`",
		"SHOW TABLE STATUS FROM `es_extended`",
		"SHOW FULL TABLES FROM `es_extended`",
		"SHOW FULL COLUMNS FROM `es_extended`.`items`",
		"SHOW CREATE TABLE `es_extended`.`items`",
		"SHOW INDEXES FROM `items` FROM `es_extended`",
		"SHOW TRIGGERS FROM `es_extended` LIKE 'items'",
		"SELECT * FROM `information_schema`.`SCHEMATA` ORDER BY `SCHEMA_NAME`",
		"SELECT `SCHEMA_NAME` FROM `information_schema`.`SCHEMATA`",
		"SELECT * FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='es_extended' AND TABLE_NAME='items' ORDER BY ORDINAL_POSITION",
		"SELECT *, EVENT_SCHEMA AS `Db`, EVENT_NAME AS `Name` FROM information_schema.`EVENTS` WHERE `EVENT_SCHEMA`='es_extended'",
		"SELECT `DEFAULT_COLLATION_NAME` FROM `information_schema`.`SCHEMATA` WHERE `SCHEMA_NAME`='es_extended'",
		"SELECT * FROM `information_schema`.`ROUTINES` WHERE `ROUTINE_SCHEMA`='es_extended'",
		"SELECT TABLE_NAME, AUTO_INCREMENT FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE()",
		"SELECT * FROM `es_extended`.`items` LIMIT 1000",
		"SELECT COUNT(*) FROM `es_extended`.`items`",
		"UPDATE `es_extended`.`items` SET `label`='Brood' WHERE  `name`='bread' LIMIT 1",
		"SELECT `name`, LEFT(`label`, 256) FROM `es_extended`.`items` LIMIT 1000",
		"START TRANSACTION",
		"COMMIT",
		"SELECT 1 FROM DUAL",
		"/* ping */ SELECT 1",
		"SELECT NOW(), CURDATE(), UNIX_TIMESTAMP()",
		"SELECT DATABASE()",
		"EXPLAIN SELECT * FROM items",
		"LOCK TABLES items WRITE",
		"UNLOCK TABLES",
		"FLUSH PRIVILEGES",
		"CREATE INDEX idx_label ON items (label)",
		"ALTER TABLE items ADD COLUMN `rare` TINYINT(1) NOT NULL DEFAULT 0 AFTER `weight`",
		"ALTER TABLE items ADD COLUMN IF NOT EXISTS `can_remove` TINYINT(1) NOT NULL DEFAULT 1",
		"ALTER TABLE items MODIFY `weight` FLOAT NOT NULL DEFAULT 1",
		"ALTER TABLE items CHANGE `rare` `is_rare` TINYINT(1) NOT NULL DEFAULT 0",
		"INSERT INTO items (name, label) VALUES ('phone', 'Phone') ON DUPLICATE KEY UPDATE label = VALUES(label)",
		"INSERT INTO items SET name = 'radio', label = 'Radio'",
		"DELETE FROM items WHERE name = 'radio'",
		"SELECT IFNULL(MAX(weight), 0) AS w FROM items",
		"SELECT * FROM items WHERE name IN ('bread', 'water') AND weight BETWEEN 0 AND 5 ORDER BY label ASC",
		"SELECT name FROM items WHERE label LIKE '%ate%' OR label REGEXP '^Ph'",
		"SELECT JSON_OBJECT('a', 1, 'b', 'x')",
		"SELECT CAST('12' AS UNSIGNED) + 1, CONCAT('a', 1), LPAD('5', 3, '0')",
		"SELECT DATE_FORMAT('2026-01-02 03:04:05', '%d/%m/%Y'), DATE_ADD('2026-01-31', INTERVAL 1 MONTH)",
		"SELECT * FROM items i WHERE EXISTS (SELECT 1 FROM items j WHERE j.name = i.name)",
		"DROP TABLE IF EXISTS nope",
		"CREATE TABLE IF NOT EXISTS `addon_account` (`name` varchar(60) NOT NULL, `label` varchar(100) NOT NULL, `shared` int(11) NOT NULL, PRIMARY KEY (`name`)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4",
		"INSERT IGNORE INTO addon_account (name, label, shared) VALUES ('society_police', 'Police', 1)",
		"TRUNCATE TABLE addon_account",
		"DROP TABLE addon_account",
	} {
		if _, err := s.Exec(q, nil); err != nil {
			t.Errorf("%s\n  -> %v", q, err)
		}
	}
	expect(t, s, "SELECT name, label, weight, is_rare, can_remove FROM items ORDER BY name", "bread|Brood|1|0|1\nphone|Phone|1|0|1\nwater|Water|1|0|1")
}
