package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/ItsJeDevLucas/duodb/importer"
)

var errImportOff = errors.New("import is switched off on this server ([features] import = false)")

type importRequest struct {
	Source        string   `json:"source"`
	Tables        []string `json:"tables"`
	Prefix        string   `json:"prefix"`
	Replace       bool     `json:"replace"`
	ParseJSONText *bool    `json:"parse_json_text"` // default true
}

func (s *server) readImport(w http.ResponseWriter, r *http.Request) (importRequest, bool) {
	var req importRequest
	if !s.allowImport {
		writeErr(w, http.StatusForbidden, errImportOff)
		return req, false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return req, false
	}
	if req.Source == "" {
		writeErr(w, http.StatusBadRequest, errors.New("source is required, for example mysql://user:pass@127.0.0.1:3306/es_extended"))
		return req, false
	}
	return req, true
}

func (s *server) importInspect(w http.ResponseWriter, r *http.Request) {
	req, ok := s.readImport(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	src, err := importer.Open(ctx, req.Source)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	defer src.Close()
	tables, err := src.Tables(ctx)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	for i := range tables {
		tables[i].Collection = importer.CollectionName(req.Prefix, tables[i].Name)
	}
	if tables == nil {
		tables = []importer.Table{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"kind":     src.Kind(),
		"database": src.Database(),
		"tables":   tables,
	})
}

// importRun streams one JSON object per line:
//
//	{"progress": {"table": ..., "collection": ..., "done": 10, "total": 50}}
//	{"done": true, "summary": {"tables": 3, "documents": 120}}
//	{"error": "..."}  (instead of done, when it stops)
//
// Closing the request stops the import.
func (s *server) importRun(w http.ResponseWriter, r *http.Request) {
	req, ok := s.readImport(w, r)
	if !ok {
		return
	}
	if !s.importing.TryLock() {
		writeErr(w, http.StatusConflict, errors.New("another import is already running"))
		return
	}
	defer s.importing.Unlock()

	octx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	src, err := importer.Open(octx, req.Source)
	cancel()
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	defer src.Close()

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	send := func(v any) {
		_ = enc.Encode(v)
		if flusher != nil {
			flusher.Flush()
		}
	}
	opts := importer.Options{
		Tables:        req.Tables,
		Prefix:        req.Prefix,
		Replace:       req.Replace,
		ParseJSONText: req.ParseJSONText == nil || *req.ParseJSONText,
	}
	var last time.Time
	sum, err := importer.Run(r.Context(), s.d, src, opts, func(p importer.Progress) {
		if p.Finished || p.Done == 0 || time.Since(last) > 150*time.Millisecond {
			last = time.Now()
			send(map[string]any{"progress": p})
		}
	})
	if err != nil {
		send(map[string]any{"error": err.Error(), "summary": sum})
		return
	}
	send(map[string]any{"done": true, "summary": sum})
}
