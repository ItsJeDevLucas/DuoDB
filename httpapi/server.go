// Package httpapi serves DuoDB's document and key-value APIs over HTTP/JSON.
//
//	GET    /v1/health
//	GET    /v1/kv/{bucket}?prefix=p           list keys
//	GET    /v1/kv/{bucket}/{key}              {"value": "..."}
//	PUT    /v1/kv/{bucket}/{key}              {"value": "...", "ttl_seconds": 60}
//	DELETE /v1/kv/{bucket}/{key}
//	GET    /v1/collections
//	POST   /v1/collections/{coll}/docs        document -> {"_id": "..."}
//	GET    /v1/collections/{coll}/docs/{id}
//	PUT    /v1/collections/{coll}/docs/{id}   replace
//	PATCH  /v1/collections/{coll}/docs/{id}   merge fields (dotted paths, null removes)
//	DELETE /v1/collections/{coll}/docs/{id}
//	POST   /v1/collections/{coll}/find        {"filter": {...}, "sort": "-age", "limit": 10, "skip": 0}
//	DELETE /v1/collections/{coll}             drop a collection and its documents
//	GET    /v1/kv                             list buckets
//	GET    /v1/stats                          counts, sizes, uptime
//	GET    /v1/backup                         every document and key as JSON lines
//	POST   /v1/restore?mode=merge|replace     load a backup (one transaction)
//	POST   /v1/import/inspect                 {"source": "mysql://..."} -> tables
//	POST   /v1/import/run                     {"source": ..., "tables": [...]} -> NDJSON progress
package httpapi

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ItsJeDevLucas/duodb/db"
)

const maxBody = 16 << 20

// Options configures New.
type Options struct {
	Token       string // if set, required as "Authorization: Bearer <token>"
	Version     string
	AllowImport bool // serve /v1/import/*
}

// Handler returns the HTTP handler for d with import switched off. If token is
// not empty, every request except /v1/health must send "Authorization: Bearer <token>".
func Handler(d *db.DB, token, version string) http.Handler {
	return New(d, Options{Token: token, Version: version})
}

// New returns the HTTP handler for d.
func New(d *db.DB, o Options) http.Handler {
	token := o.Token
	s := &server{d: d, version: o.Version, started: time.Now(), allowImport: o.AllowImport}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/import/inspect", s.importInspect)
	mux.HandleFunc("POST /v1/import/run", s.importRun)
	mux.HandleFunc("GET /v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": o.Version})
	})
	mux.HandleFunc("GET /v1/stats", s.stats)
	mux.HandleFunc("POST /v1/sql", s.sqlQuery)
	mux.HandleFunc("GET /v1/kv", s.buckets)
	mux.HandleFunc("GET /v1/backup", s.backup)
	mux.HandleFunc("POST /v1/restore", s.restore)
	mux.HandleFunc("DELETE /v1/collections/{coll}", s.drop)
	mux.HandleFunc("GET /v1/kv/{bucket}", s.kvList)
	mux.HandleFunc("GET /v1/kv/{bucket}/{key}", s.kvGet)
	mux.HandleFunc("PUT /v1/kv/{bucket}/{key}", s.kvPut)
	mux.HandleFunc("DELETE /v1/kv/{bucket}/{key}", s.kvDelete)
	mux.HandleFunc("GET /v1/collections", s.collections)
	mux.HandleFunc("POST /v1/collections/{coll}/docs", s.insert)
	mux.HandleFunc("GET /v1/collections/{coll}/docs/{id}", s.getDoc)
	mux.HandleFunc("PUT /v1/collections/{coll}/docs/{id}", s.replace)
	mux.HandleFunc("PATCH /v1/collections/{coll}/docs/{id}", s.patch)
	mux.HandleFunc("DELETE /v1/collections/{coll}/docs/{id}", s.deleteDoc)
	mux.HandleFunc("POST /v1/collections/{coll}/find", s.find)
	mux.HandleFunc("GET /v1/collections/{coll}/indexes", s.indexes)
	mux.HandleFunc("POST /v1/collections/{coll}/indexes", s.createIndex)
	mux.HandleFunc("DELETE /v1/collections/{coll}/indexes/{name}", s.dropIndex)
	if token == "" {
		return mux
	}
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/health" && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			writeErr(w, http.StatusUnauthorized, errors.New("missing or wrong auth token"))
			return
		}
		mux.ServeHTTP(w, r)
	})
}

type server struct {
	d           *db.DB
	version     string
	started     time.Time
	allowImport bool
	importing   sync.Mutex // one import at a time
}

func (s *server) stats(w http.ResponseWriter, r *http.Request) {
	st, err := s.d.Stats()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":        s.version,
		"uptime_seconds": int64(time.Since(s.started).Seconds()),
		"stats":          st,
	})
}

func (s *server) backup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", `attachment; filename="duodb-backup-`+time.Now().Format("2006-01-02-1504")+`.jsonl"`)
	_, _, _ = s.d.Backup(w)
}

func (s *server) restore(w http.ResponseWriter, r *http.Request) {
	mode := r.URL.Query().Get("mode")
	if mode != "" && mode != "merge" && mode != "replace" {
		writeErr(w, http.StatusBadRequest, errors.New("mode must be merge or replace"))
		return
	}
	docs, keys, err := s.d.Restore(http.MaxBytesReader(w, r.Body, 1<<30), mode == "replace")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"documents": docs, "keys": keys})
}

func (s *server) buckets(w http.ResponseWriter, r *http.Request) {
	b, err := s.d.Buckets()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if b == nil {
		b = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"buckets": b})
}

func (s *server) drop(w http.ResponseWriter, r *http.Request) {
	if err := s.d.DropCollection(r.PathValue("coll")); err != nil {
		writeErr(w, statusFor(err), err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func statusFor(err error) int {
	switch {
	case errors.Is(err, db.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, db.ErrDuplicateID), errors.Is(err, db.ErrUnique), errors.Is(err, db.ErrIndexExists), errors.Is(err, db.ErrSQLIndex):
		return http.StatusConflict
	}
	return http.StatusBadRequest
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	dec.UseNumber()
	return dec.Decode(v)
}

func (s *server) kvList(w http.ResponseWriter, r *http.Request) {
	keys := []string{}
	err := s.d.Scan(r.PathValue("bucket"), r.URL.Query().Get("prefix"), func(k string, _ []byte) bool {
		keys = append(keys, k)
		return len(keys) < 10000
	})
	if err != nil {
		writeErr(w, statusFor(err), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func (s *server) kvGet(w http.ResponseWriter, r *http.Request) {
	v, exp, ok, err := s.d.GetWithExpiry(r.PathValue("bucket"), r.PathValue("key"))
	if err != nil {
		writeErr(w, statusFor(err), err)
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, db.ErrNotFound)
		return
	}
	out := map[string]any{"value": string(v)}
	if !exp.IsZero() {
		out["expires_at"] = exp.UnixMilli()
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) kvPut(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Value      *string `json:"value"`
		TTLSeconds int64   `json:"ttl_seconds"`
	}
	if err := readJSON(r, &body); err != nil || body.Value == nil || body.TTLSeconds < 0 {
		writeErr(w, http.StatusBadRequest, errors.New(`body must be {"value": "...", "ttl_seconds": 0}`))
		return
	}
	err := s.d.Put(r.PathValue("bucket"), r.PathValue("key"), []byte(*body.Value), time.Duration(body.TTLSeconds)*time.Second)
	if err != nil {
		writeErr(w, statusFor(err), err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) kvDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Delete(r.PathValue("bucket"), r.PathValue("key")); err != nil {
		writeErr(w, statusFor(err), err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) collections(w http.ResponseWriter, r *http.Request) {
	c, err := s.d.Collections()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if c == nil {
		c = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"collections": c})
}

func (s *server) insert(w http.ResponseWriter, r *http.Request) {
	var doc db.Document
	if err := readJSON(r, &doc); err != nil || doc == nil {
		writeErr(w, http.StatusBadRequest, errors.New("body must be a JSON object"))
		return
	}
	id, err := s.d.Insert(r.PathValue("coll"), doc)
	if err != nil {
		writeErr(w, statusFor(err), err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"_id": id})
}

func (s *server) getDoc(w http.ResponseWriter, r *http.Request) {
	doc, err := s.d.GetDoc(r.PathValue("coll"), r.PathValue("id"))
	if err != nil {
		writeErr(w, statusFor(err), err)
		return
	}
	writeJSON(w, http.StatusOK, doc)
}

func (s *server) replace(w http.ResponseWriter, r *http.Request) {
	var doc db.Document
	if err := readJSON(r, &doc); err != nil || doc == nil {
		writeErr(w, http.StatusBadRequest, errors.New("body must be a JSON object"))
		return
	}
	err := s.d.Update(func(tx *db.Tx) error { return tx.Replace(r.PathValue("coll"), r.PathValue("id"), doc) })
	if err != nil {
		writeErr(w, statusFor(err), err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) patch(w http.ResponseWriter, r *http.Request) {
	var fields db.Document
	if err := readJSON(r, &fields); err != nil || fields == nil {
		writeErr(w, http.StatusBadRequest, errors.New("body must be a JSON object"))
		return
	}
	if err := s.d.Patch(r.PathValue("coll"), r.PathValue("id"), fields); err != nil {
		writeErr(w, statusFor(err), err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) deleteDoc(w http.ResponseWriter, r *http.Request) {
	if err := s.d.DeleteDoc(r.PathValue("coll"), r.PathValue("id")); err != nil {
		writeErr(w, statusFor(err), err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) find(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Filter db.Document `json:"filter"`
		Sort   string      `json:"sort"`
		Limit  int         `json:"limit"`
		Skip   int         `json:"skip"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &body); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	if body.Limit < 0 || body.Skip < 0 {
		writeErr(w, http.StatusBadRequest, errors.New("limit and skip must be >= 0"))
		return
	}
	docs, total, err := s.d.FindPage(r.PathValue("coll"), body.Filter, db.FindOptions{Sort: body.Sort, Limit: body.Limit, Skip: body.Skip})
	if err != nil {
		writeErr(w, statusFor(err), err)
		return
	}
	if docs == nil {
		docs = []db.Document{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"docs": docs, "total": total})
}

func (s *server) indexes(w http.ResponseWriter, r *http.Request) {
	list, err := s.d.Indexes(r.PathValue("coll"))
	if err != nil {
		writeErr(w, statusFor(err), err)
		return
	}
	if list == nil {
		list = []db.Index{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"indexes": list})
}

func (s *server) createIndex(w http.ResponseWriter, r *http.Request) {
	var ix db.Index
	if err := readJSON(r, &ix); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New(`body must be {"name": "...", "fields": ["..."], "unique": false}`))
		return
	}
	if ix.Name == "" && len(ix.Fields) > 0 {
		ix.Name = strings.Join(ix.Fields, "_")
	}
	ix.Source = ""
	if err := s.d.CreateIndex(r.PathValue("coll"), ix); err != nil {
		writeErr(w, statusFor(err), err)
		return
	}
	writeJSON(w, http.StatusCreated, ix)
}

func (s *server) dropIndex(w http.ResponseWriter, r *http.Request) {
	if err := s.d.DropIndex(r.PathValue("coll"), r.PathValue("name")); err != nil {
		writeErr(w, statusFor(err), err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
