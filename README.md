<p align="center"><img src="assets/wordmark.png" width="300" alt="DuoDB"></p>
<h1 align="center">DuoDB</h1>
<p align="center">A lightweight, open source database for <b>SQL</b> and <b>NoSQL</b> on one store.<br>
JSON documents, key-value and (soon) SQL, configured with one TOML file.</p>

<p align="center">
<a href="#quick-start">Quick start</a> ·
<a href="#http-api">HTTP API</a> ·
<a href="#roadmap-to-v1">Roadmap</a> ·
<a href="https://github.com/ItsJeDevLucas/duodb-client">Desktop client</a>
</p>

> Early development (0.1.0-dev). The storage core, key-value and document APIs, HTTP API and config work. SQL and the MySQL-protocol server are next.

This repository holds the engine and the server. The desktop app (`duodb-gui.exe`) and command-line client (`duodb.exe`) live in [duodb-client](https://github.com/ItsJeDevLucas/duodb-client).

## Features
- **One store, two views**: tables, document collections and key-value buckets are key ranges in a single ordered key-value engine, so one transaction can change all of them.
- **Server**: `duodb-server` serves documents and key-value over HTTP/JSON. MySQL-protocol connections for SQL are planned.
- **Embedded**: import the Go package and run the database inside your own program, the way SQLite works.
- **Clients**: `duodb-gui.exe`, `duodb.exe` and a Go client library. Existing MySQL clients (oxmysql, HeidiSQL, DBeaver) are meant to connect unchanged once the MySQL protocol lands.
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

## Admin panel
While the server runs, open `http://127.0.0.1:8090/admin/`. It is the same app as `duodb-gui.exe`: browse and edit collections and keys, import, back up and restore.

When `server.http.auth_token` is set, you log in with that token. The browser gets a session cookie (HttpOnly, SameSite=Strict) and never sees the token. Turn the panel off with `[features] admin_panel = false`.

## Import
Every table (or Mongo collection) becomes a DuoDB collection and every row a document.

- The primary key becomes `_id`. Composite keys are joined with `:`; tables without one get `table-1`, `table-2`, ...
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
| GET | `/v1/kv` | List buckets |
| GET | `/v1/kv/{bucket}?prefix=p` | List keys |
| GET / PUT / DELETE | `/v1/kv/{bucket}/{key}` | Key-value; PUT body `{"value": "...", "ttl_seconds": 60}` |
| GET | `/v1/stats` | Counts, storage size, uptime |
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
- [ ] Paged on-disk B+tree (data no longer has to fit in memory) and MVCC snapshots
- [ ] SQL: CREATE/DROP TABLE, INSERT, UPDATE, DELETE, SELECT with WHERE, ORDER BY, LIMIT, joins, aggregates
- [ ] Secondary indexes for tables and JSON paths
- [ ] MySQL wire protocol server, tested against oxmysql and an ESX schema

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
