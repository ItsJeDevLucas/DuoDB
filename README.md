<p align="center"><img src="assets/wordmark.png" width="300" alt="DuoDB"></p>
<h1 align="center">DuoDB</h1>
<p align="center">A lightweight, open source database for <b>SQL</b> and <b>NoSQL</b> on one store.<br>
SQL tables, JSON documents and key-value, configured with one TOML file.<br>
Speaks the MySQL protocol, so oxmysql, HeidiSQL and other MySQL clients connect unchanged.</p>

<p align="center">
<a href="#quick-start">Quick start</a> ·
<a href="#sql-and-the-mysql-protocol">SQL / FiveM</a> ·
<a href="#indexes">Indexes</a> ·
<a href="#http-api">HTTP API</a> ·
<a href="#roadmap-to-v1">Roadmap</a> ·
<a href="https://github.com/ItsJeDevLucas/duodb-client">Desktop client</a>
</p>

> Early development, but every part on the roadmap below works: storage on disk that does not have to fit in memory, key-value and documents, SQL over the MySQL protocol, and indexes.

This repository holds the engine and the server. The desktop app (`duodb-gui.exe`) and command-line client (`duodb.exe`) live in [duodb-client](https://github.com/ItsJeDevLucas/duodb-client).

## Features
- **One store, two views**: tables, document collections and key-value buckets are key ranges in a single ordered key-value engine, so one transaction can change all of them.
- **Server**: `duodb-server` serves SQL over the MySQL protocol and documents and key-value over HTTP/JSON.
- **Bigger than memory**: data lives in a paged B+tree on disk; only the pages in use are cached.
- **Readers never wait**: every read works on a snapshot, so a long `SELECT` or an open transaction does not block anyone else.
- **Indexes** on table columns and on JSON paths in documents.
- **Embedded**: import the Go package and run the database inside your own program, the way SQLite works.
- **Clients**: `duodb-gui.exe`, `duodb.exe` and a Go client library, plus any MySQL client or driver (oxmysql, mysql2, HeidiSQL, DBeaver, the `mysql` command line).
- **Admin panel** built into the server.
- **Import** from MySQL, MariaDB, PostgreSQL or MongoDB.

## Quick start
Downloads for Windows (`duodb-server.exe`), Linux and macOS are attached to each GitHub release.

On Windows, double-click `duodb-server.exe`. A window shows where the data is stored and which address to connect to. Keep it open while you use the database and press **Ctrl+C** to stop. If something goes wrong, the error stays on screen.

From a terminal:

```sh
duodb-server                          # uses duodb.toml next to the exe, if there is one
duodb-server serve -config duodb.toml
```

Relative paths in the config (such as `storage.dir = "./data"`) are resolved from the config file's folder, or from the exe's folder when there is no config file.

Only one process can open a data folder at a time. A second server, or an import, on the same folder stops with a clear message instead of corrupting data.

## SQL and the MySQL protocol
`duodb-server` listens for MySQL connections on `127.0.0.1:3306` by default (`[server.mysql]` in `duodb.toml`). A table is a collection, a row is a document, and a column is a field, so the same data is visible through SQL, the document API and the admin panel.

**FiveM (oxmysql):** stop MySQL/MariaDB, start DuoDB, and point oxmysql at it:

```cfg
set mysql_connection_string "mysql://root@127.0.0.1:3306/es_extended?charset=utf8mb4"
```

The database name can be anything; DuoDB has one namespace. With `server.mysql.password` empty any login is accepted, so keep the address on 127.0.0.1 or set a password. If MySQL must keep running on 3306, use `addr = "127.0.0.1:3307"` and put that port in the connection string.

**Moving an existing ESX/QBCore database:** import it (see [Import](#import)). For MySQL and MariaDB the import keeps each table's definition (column types, primary and unique keys, defaults, `AUTO_INCREMENT`), so resources see the same tables as before.

What works:
- `CREATE TABLE [IF NOT EXISTS]`, `ALTER TABLE` (add, drop, modify, change and rename columns; primary keys, unique keys and indexes), `DROP TABLE`, `TRUNCATE`, `CREATE TABLE ... LIKE`
- `CREATE [UNIQUE] INDEX`, `DROP INDEX`, `KEY`/`INDEX` in `CREATE TABLE`
- `INSERT` (multi-row, `SET`, `SELECT`, `IGNORE`, `ON DUPLICATE KEY UPDATE`), `REPLACE`, `UPDATE` and `DELETE` with `ORDER BY`/`LIMIT`
- `SELECT` with joins (inner, left, right, cross), subqueries, derived tables, `GROUP BY`/`HAVING`, aggregates, `DISTINCT`, `UNION`, `ORDER BY`, `LIMIT`
- About 150 MySQL functions: string, number, date (`NOW`, `DATE_FORMAT`, `DATE_ADD`, `UNIX_TIMESTAMP`, ...) and JSON (`JSON_EXTRACT`, `->>`, `JSON_SET`, ...)
- Transactions (`BEGIN`/`COMMIT`/`ROLLBACK`), prepared statements, multiple statements, `LAST_INSERT_ID()`, MySQL error codes (1062 duplicate entry, 1146 no such table, ...)
- `SHOW TABLES/COLUMNS/CREATE TABLE/INDEX/TABLE STATUS/VARIABLES/PROCESSLIST` and `information_schema` for tools like HeidiSQL

Good to know:
- Text comparisons ignore case, like MySQL's default `utf8mb4_general_ci`. Text primary keys do too: `'ABC'` and `'abc'` are the same key.
- Lookups by primary key or by an indexed column are direct (see [Indexes](#indexes)). Other `WHERE` clauses read the whole table.
- One transaction writes at a time. Reads outside a transaction never wait: they see the last committed data. A transaction that gets no statement for 60 seconds is rolled back, so a client that forgets `COMMIT` cannot block other writers.
- Not supported yet: stored procedures, triggers, views, foreign key checks, `WITH` (CTEs), window functions, SSL.

## Indexes
An index makes lookups on its columns or fields read only the matching rows instead of the whole table. On a table of 20,000 rows, `WHERE owner = ?` goes from about 40 ms to well under 1 ms.

**SQL tables** get an index for every `KEY`, `INDEX` and `UNIQUE KEY`, the same as in MySQL:

```sql
CREATE TABLE owned_vehicles (owner VARCHAR(60), plate VARCHAR(12) PRIMARY KEY, KEY owner (owner));
CREATE INDEX job ON users (job, job_grade);
ALTER TABLE users ADD INDEX (last_seen), DROP INDEX job;
```

DuoDB uses them for `=`, `IN`, `<`, `>`, `BETWEEN`, for joins (`JOIN owned_vehicles v ON v.owner = u.identifier`), and for `UPDATE`/`DELETE ... WHERE`. Imports from MySQL and MariaDB keep the keys of every table.

**Documents** can have indexes on any field, also nested ones, from the admin panel (**Indexes** tab of a collection), `duodb.exe index add players job.name`, the HTTP API, or the config:

```toml
[collections.players]
indexes = ["citizenid", "job.name"]
```

`find` filters then use them for equality, `$in` and ranges. A unique index (`"unique": true`) refuses a second document with the same value; documents without the field do not count.

Text in an index ignores case and trailing spaces, like MySQL. Document filters still compare exactly.

## Storage
The data folder holds two files:

- `data.db`: a copy-on-write B+tree of 4 KiB pages. Only the pages in use are kept in memory (`storage.cache_mb`, 64 MiB by default), so the data can be much bigger than RAM.
- `wal.log`: every commit is written here first. Once it passes `storage.compact_after_bytes` (64 MiB), it is merged into `data.db` and emptied. After a crash, the log is replayed on start.

A crash at any moment loses no committed transaction (with `sync = "always"`) and never leaves a half-written state: the tree is only switched to its new version after all its pages are on disk.

**Upgrading from v0.3:** the first start moves the old `wal.log` into `data.db`. This is one-way: v0.3 can not read the new format, so make a backup first (admin panel or `GET /v1/backup`). Tables made with v0.3 only had their primary and unique keys stored; add the plain keys back with `CREATE INDEX`, or import again.

## Admin panel
While the server runs, open `http://127.0.0.1:8090/admin/`. It is the same app as `duodb-gui.exe`: run SQL, browse and edit collections and keys, import, back up and restore.

When `server.http.auth_token` is set, you log in with that token. The browser gets a session cookie (HttpOnly, SameSite=Strict) and never sees the token. Turn the panel off with `[features] admin_panel = false`.

## Import
Every table (or Mongo collection) becomes a DuoDB collection and every row a document.

- The primary key becomes `_id`. Composite keys are joined with `:`; tables without one get `table-1`, `table-2`, ...
- From MySQL and MariaDB the table definition is kept too, for SQL clients. Text keys are then stored in lower case, the way MySQL compares them.
- Text columns holding JSON objects or arrays, like ESX `accounts` and `inventory`, become real objects unless you turn that off.
- Big integers stay exact.
- Running an import again overwrites documents with the same `_id`.

**From the admin panel or `duodb-gui.exe`:** open **Import**, pick the source, choose tables and watch the progress.

**From the command line,** with the server stopped:

```sh
duodb-server import -list mariadb://root:pass@127.0.0.1:3306/es_extended
duodb-server import -prefix esx_ mariadb://root:pass@127.0.0.1:3306/es_extended
duodb-server import -tables players,vehicles -replace postgres://postgres:pass@127.0.0.1:5432/game
duodb-server import mongodb://user:pass@127.0.0.1:27017/game?authSource=admin
```

**Over the API:** `POST /v1/import/inspect {"source": "..."}` lists the tables. `POST /v1/import/run {"source": "...", "tables": [...], "prefix": "", "replace": false}` streams progress as JSON lines.

Turn import off with `[features] import = false`; the server then never connects to other databases.

## HTTP API

> Set `server.http.auth_token` and send `Authorization: Bearer <token>` before exposing the server beyond 127.0.0.1.

| Method | Path | Does |
|---|---|---|
| GET | `/v1/health` | Version check, no token needed |
| GET | `/v1/collections` | List collections |
| DELETE | `/v1/collections/{coll}` | Drop a collection |
| POST | `/v1/collections/{coll}/docs` | Insert a document |
| GET / PUT / PATCH / DELETE | `/v1/collections/{coll}/docs/{id}` | Read, replace, merge, delete |
| POST | `/v1/collections/{coll}/find` | `{"filter": {...}, "sort": "-field", "limit": 10}` |
| GET | `/v1/collections/{coll}/indexes` | List indexes |
| POST | `/v1/collections/{coll}/indexes` | `{"fields": ["job.name"], "name": "job", "unique": false}` |
| DELETE | `/v1/collections/{coll}/indexes/{name}` | Drop an index |
| GET | `/v1/kv` | List buckets |
| GET | `/v1/kv/{bucket}?prefix=p` | List keys |
| GET / PUT / DELETE | `/v1/kv/{bucket}/{key}` | Key-value; PUT body `{"value": "...", "ttl_seconds": 60}` |
| GET | `/v1/stats` | Counts, storage size, uptime |
| POST | `/v1/sql` | Run SQL: `{"query": "SELECT * FROM users WHERE job = ?", "args": ["police"]}` |
| GET | `/v1/backup` | Every document and key as JSON lines |
| POST | `/v1/restore?mode=merge\|replace` | Load a backup in one transaction |
| POST | `/v1/import/inspect` | List tables of a MySQL/MariaDB, PostgreSQL or MongoDB source |
| POST | `/v1/import/run` | Import tables, progress as JSON lines |

## Embedded example

```go
d, _ := db.OpenMemory() // or db.Open(cfg) for a persistent database
defer d.Close()

id, _ := d.Insert("players", db.Document{"name": "Lucas", "job": map[string]any{"name": "police", "grade": 3}})
d.Patch("players", id, db.Document{"job.grade": 4})
admins, _ := d.Find("players", db.Document{"job.grade": db.Document{"$gte": 4}}, db.FindOptions{Sort: "-job.grade"})

d.CreateIndex("players", db.Index{Name: "job", Fields: []string{"job.name"}}) // find on job.name now uses it

d.Put("sessions", "lucas", []byte("online"), time.Hour) // key-value with TTL

// Key-value and documents in one atomic transaction
d.Update(func(tx *db.Tx) error {
    tx.Put("sessions", "lucas", []byte("offline"), 0)
    return tx.Patch("players", id, db.Document{"online": false})
})
```

## Configuration
Settings are applied in this order: defaults, then `duodb.toml`, then `DUODB_*` environment variables. See [`duodb.example.toml`](duodb.example.toml).

```sh
duodb-server config check duodb.toml
duodb-server config defaults
```

## Roadmap to v1
- [x] Storage core: write-ahead log, crash recovery, compaction, TTL, atomic transactions
- [x] Key-value API
- [x] Document API with filters (`$eq $ne $gt $gte $lt $lte $in $exists`), sorting, nested paths
- [x] TOML config with env overrides and validation
- [x] HTTP/JSON API with optional token auth
- [x] Command-line client `duodb.exe` (separate repo)
- [x] Backup and restore
- [x] Import from MySQL/MariaDB, PostgreSQL and MongoDB
- [x] Web admin panel
- [x] Paged on-disk B+tree (data no longer has to fit in memory) and MVCC snapshots
- [x] SQL: CREATE/ALTER/DROP TABLE, INSERT, UPDATE, DELETE, SELECT with WHERE, ORDER BY, LIMIT, joins, aggregates, transactions
- [x] Secondary indexes for tables and JSON paths
- [x] MySQL wire protocol server, tested with mysql2 the way oxmysql uses it and an ESX schema

## Development

```sh
go test -race ./...

# Importer tests against real databases (optional)
DUODB_TEST_MYSQL=mysql://root:pw@127.0.0.1:3306/test \
DUODB_TEST_POSTGRES=postgres://postgres:pw@127.0.0.1:5432/postgres?sslmode=disable \
DUODB_TEST_MONGO=mongodb://127.0.0.1:27017/test go test ./importer
```

The static website lives in `website/` (plain HTML, no build step); host it on GitHub Pages or any web host.

`webui/ui` is a copy of the desktop client's UI. After changing it in duodb-client, run `scripts/sync-webui.sh ../duodb-client`.

## License
Apache-2.0. See [LICENSE](LICENSE).
