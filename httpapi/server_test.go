package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ItsJeDevLucas/duodb/db"
)

func do(t *testing.T, h http.Handler, method, path, body, token string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	if rec.Body.Len() > 0 {
		dec := json.NewDecoder(rec.Body)
		dec.UseNumber()
		dec.Decode(&out)
	}
	return rec.Code, out
}

func TestHTTPRoundTrip(t *testing.T) {
	d, _ := db.OpenMemory()
	defer d.Close()
	h := Handler(d, "secret", "test")

	if code, _ := do(t, h, "GET", "/v1/health", "", ""); code != 200 {
		t.Fatal("health should not need a token")
	}
	if code, _ := do(t, h, "GET", "/v1/collections", "", "wrong"); code != 401 {
		t.Fatalf("want 401, got %d", code)
	}

	code, out := do(t, h, "POST", "/v1/collections/players/docs", `{"_id":"steam:1100001","citizenid":76561198000000001,"money":500}`, "secret")
	if code != 201 || out["_id"] != "steam:1100001" {
		t.Fatalf("insert: %d %v", code, out)
	}
	if code, _ := do(t, h, "POST", "/v1/collections/players/docs", `{"_id":"steam:1100001"}`, "secret"); code != 409 {
		t.Fatalf("duplicate: %d", code)
	}
	if code, _ := do(t, h, "PATCH", "/v1/collections/players/docs/steam:1100001", `{"money":750}`, "secret"); code != 204 {
		t.Fatalf("patch: %d", code)
	}
	code, out = do(t, h, "GET", "/v1/collections/players/docs/steam:1100001", "", "secret")
	if code != 200 || out["money"] != json.Number("750") || out["citizenid"] != json.Number("76561198000000001") {
		t.Fatalf("get: %d %v (large integers must stay exact)", code, out)
	}
	code, out = do(t, h, "POST", "/v1/collections/players/find", `{"filter":{"money":{"$gt":600}}}`, "secret")
	if code != 200 || len(out["docs"].([]any)) != 1 {
		t.Fatalf("find: %d %v", code, out)
	}

	if code, _ := do(t, h, "PUT", "/v1/kv/sessions/lucas", `{"value":"online","ttl_seconds":60}`, "secret"); code != 204 {
		t.Fatalf("kv put: %d", code)
	}
	code, out = do(t, h, "GET", "/v1/kv/sessions/lucas", "", "secret")
	if code != 200 || out["value"] != "online" {
		t.Fatalf("kv get: %d %v", code, out)
	}
	if code, _ := do(t, h, "DELETE", "/v1/collections/players/docs/nope", "", "secret"); code != 404 {
		t.Fatalf("delete missing: %d", code)
	}
}

func TestImportSwitch(t *testing.T) {
	d, _ := db.OpenMemory()
	defer d.Close()
	off := Handler(d, "", "test")
	if code, _ := do(t, off, "POST", "/v1/import/inspect", `{"source":"mysql://x@127.0.0.1:1/db"}`, ""); code != 403 {
		t.Fatalf("import off: want 403, got %d", code)
	}
	on := New(d, Options{AllowImport: true})
	if code, _ := do(t, on, "POST", "/v1/import/inspect", `{}`, ""); code != 400 {
		t.Fatalf("no source: want 400, got %d", code)
	}
	if code, out := do(t, on, "POST", "/v1/import/run", `{"source":"sqlite://x"}`, ""); code != 502 || out["error"] == nil {
		t.Fatalf("bad scheme: got %d %v", code, out)
	}
}

func TestSQLEndpoint(t *testing.T) {
	d, _ := db.OpenMemory()
	defer d.Close()
	h := New(d, Options{Version: "test"})
	do := func(body string) (int, map[string]any) {
		req := httptest.NewRequest("POST", "/v1/sql", strings.NewReader(body))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		dec := json.NewDecoder(rec.Body)
		dec.UseNumber()
		_ = dec.Decode(&out)
		return rec.Code, out
	}
	code, out := do(`{"query": "CREATE TABLE t (id BIGINT UNSIGNED PRIMARY KEY, name VARCHAR(20)); INSERT INTO t VALUES (?, ?)", "args": [76561198012345678, "Ann"]}`)
	if code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	code, out = do(`{"query": "SELECT id, name FROM t"}`)
	res := out["results"].([]any)[0].(map[string]any)
	row := res["rows"].([]any)[0].([]any)
	if code != 200 || row[0] != json.Number("76561198012345678") || row[1] != "Ann" {
		t.Fatalf("%d %v", code, out)
	}
	code, out = do(`{"query": "SELECT * FROM missing"}`)
	if code != 400 || out["code"] != json.Number("1146") {
		t.Fatalf("%d %v", code, out)
	}
}

func TestIndexEndpoints(t *testing.T) {
	d, _ := db.OpenMemory()
	defer d.Close()
	h := New(d, Options{Version: "test"})
	do := func(method, path, body string) (int, string) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	do("POST", "/v1/collections/players/docs", `{"citizenid": "ABC123", "job": {"name": "police"}}`)
	if code, body := do("POST", "/v1/collections/players/indexes", `{"fields": ["job.name"]}`); code != 201 || !strings.Contains(body, `"name":"job.name"`) {
		t.Fatalf("create: %d %s", code, body)
	}
	if code, body := do("POST", "/v1/collections/players/indexes", `{"name": "cid", "fields": ["citizenid"], "unique": true}`); code != 201 {
		t.Fatalf("create unique: %d %s", code, body)
	}
	if code, body := do("POST", "/v1/collections/players/docs", `{"citizenid": "abc123"}`); code != 409 {
		t.Fatalf("duplicate: %d %s", code, body)
	}
	if code, body := do("GET", "/v1/collections/players/indexes", ""); code != 200 || !strings.Contains(body, `"unique":true`) {
		t.Fatalf("list: %d %s", code, body)
	}
	if code, body := do("POST", "/v1/collections/players/find", `{"filter": {"job.name": "police"}}`); code != 200 || !strings.Contains(body, `"total":1`) {
		t.Fatalf("find: %d %s", code, body)
	}
	if code, _ := do("DELETE", "/v1/collections/players/indexes/cid", ""); code != 204 {
		t.Fatalf("drop: %d", code)
	}
	do("POST", "/v1/sql", `{"query": "CREATE TABLE cars (plate VARCHAR(8) PRIMARY KEY, owner VARCHAR(40), KEY owner (owner))"}`)
	if code, body := do("DELETE", "/v1/collections/cars/indexes/key:owner", ""); code != 409 {
		t.Fatalf("dropping a SQL key index: %d %s", code, body)
	}
}
