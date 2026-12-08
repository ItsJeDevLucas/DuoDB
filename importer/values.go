package importer

import (
	"bytes"
	"encoding/json"
	"strings"
)

// maybeJSON turns s into an object or array when it holds one and parsing is
// enabled. Large integers stay exact.
func maybeJSON(s string, enabled bool) any {
	if !enabled {
		return s
	}
	t := strings.TrimSpace(s)
	if len(t) < 2 || !((t[0] == '{' && t[len(t)-1] == '}') || (t[0] == '[' && t[len(t)-1] == ']')) {
		return s
	}
	dec := json.NewDecoder(strings.NewReader(t))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil || dec.More() {
		return s
	}
	return v
}

// decodeJSON decodes b keeping numbers exact.
func decodeJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	err := dec.Decode(&v)
	return v, err
}

// idText renders a primary key value as an _id.
func idText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case []byte:
		return string(x)
	}
	b, _ := json.Marshal(v)
	return strings.Trim(string(b), `"`)
}
