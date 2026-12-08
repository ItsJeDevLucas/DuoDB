package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"unicode/utf8"

	sqlx "github.com/ItsJeDevLucas/duodb/sql"
)

type sqlRequest struct {
	Query string `json:"query"`
	Args  []any  `json:"args"`
}

type sqlColumn struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Table string `json:"table,omitempty"`
}

type sqlResult struct {
	Columns  []sqlColumn `json:"columns,omitempty"`
	Rows     [][]any     `json:"rows,omitempty"`
	Affected uint64      `json:"affected"`
	InsertID uint64      `json:"insert_id,omitempty"`
	Info     string      `json:"info,omitempty"`
}

// sqlValue turns a SQL value into JSON. Numbers stay exact; binary data that
// is not text is sent as base64 with a "base64:" prefix.
func sqlValue(v sqlx.Value) any {
	switch x := v.(type) {
	case nil:
		return nil
	case int64:
		return json.Number(strconv.FormatInt(x, 10))
	case uint64:
		return json.Number(strconv.FormatUint(x, 10))
	case float64:
		return x
	case sqlx.Dec:
		return json.Number(string(x))
	case []byte:
		if utf8.Valid(x) {
			return string(x)
		}
		return "base64:" + base64.StdEncoding.EncodeToString(x)
	}
	return v
}

// sqlQuery runs SQL for the admin panel and HTTP clients:
// POST /v1/sql {"query": "SELECT ...", "args": [1, "x"]}. Several statements
// separated by ; run in order; BEGIN ... COMMIT works within one request.
func (s *server) sqlQuery(w http.ResponseWriter, r *http.Request) {
	var req sqlRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Query == "" {
		writeErr(w, http.StatusBadRequest, errors.New("query is required"))
		return
	}
	sess := sqlx.NewSession(s.d, "http")
	defer sess.Close()
	args := make([]sqlx.Value, len(req.Args))
	for i, a := range req.Args {
		args[i] = sqlx.NormalizeValue(a)
	}
	results, err := sess.Exec(req.Query, args)
	out := make([]sqlResult, 0, len(results))
	for _, res := range results {
		sr := sqlResult{Affected: res.Affected, InsertID: res.InsertID, Info: res.Info}
		if res.IsQuery() {
			sr.Columns = make([]sqlColumn, len(res.Columns))
			for i, c := range res.Columns {
				sr.Columns[i] = sqlColumn{Name: c.Name, Type: c.Type, Table: c.OrgTable}
			}
			sr.Rows = make([][]any, len(res.Rows))
			for i, row := range res.Rows {
				vals := make([]any, len(row))
				for j, v := range row {
					vals[j] = sqlValue(v)
				}
				sr.Rows[i] = vals
			}
		}
		out = append(out, sr)
	}
	if err != nil {
		code, state, msg := sqlx.ErrorCode(err)
		// Statements before the failing one already ran; report them too.
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": msg, "code": code, "sqlstate": state, "results": out})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": out})
}
