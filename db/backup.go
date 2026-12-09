package db

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// GetWithExpiry reads bucket/key and its expiry time (zero if it never expires).
func (d *DB) GetWithExpiry(bucket, key string) ([]byte, time.Time, bool, error) {
	if err := validName(bucket); err != nil {
		return nil, time.Time{}, false, err
	}
	return d.eng.GetEntry(kvKey(bucket, key))
}

// BackupLine is one line of a backup file (JSON lines).
type BackupLine struct {
	Type      string          `json:"type"` // "header", "doc" or "kv"
	Version   int             `json:"version,omitempty"`
	Created   string          `json:"created,omitempty"`
	Coll      string          `json:"coll,omitempty"`
	Doc       json.RawMessage `json:"doc,omitempty"`
	Bucket    string          `json:"bucket,omitempty"`
	Key       string          `json:"key,omitempty"`
	Value     *string         `json:"value,omitempty"`
	ExpiresAt int64           `json:"expires_at,omitempty"` // unix milliseconds
}

// Backup writes every document and key-value entry to w as JSON lines.
// It returns the number of documents and keys written.
func (d *DB) Backup(w io.Writer) (docs, keys int, err error) {
	bw := bufio.NewWriter(w)
	enc := json.NewEncoder(bw)
	if err := enc.Encode(BackupLine{Type: "header", Version: 1, Created: time.Now().UTC().Format(time.RFC3339)}); err != nil {
		return 0, 0, err
	}
	var werr error
	err = d.catalogEntries(func(coll string, meta []byte) bool {
		if strings.TrimSpace(string(meta)) == "{}" {
			return true
		}
		werr = enc.Encode(BackupLine{Type: "coll", Coll: coll, Doc: meta})
		return werr == nil
	})
	if err == nil {
		err = werr
	}
	if err != nil {
		return 0, 0, err
	}
	err = d.eng.ScanEntries("doc\x00", func(k string, v []byte, _ time.Time) bool {
		rest := k[len("doc\x00"):]
		i := strings.IndexByte(rest, 0)
		if i < 0 {
			return true
		}
		werr = enc.Encode(BackupLine{Type: "doc", Coll: rest[:i], Doc: v})
		docs++
		return werr == nil
	})
	if err == nil {
		err = werr
	}
	if err != nil {
		return docs, keys, err
	}
	err = d.eng.ScanEntries("kv\x00", func(k string, v []byte, exp time.Time) bool {
		rest := k[len("kv\x00"):]
		i := strings.IndexByte(rest, 0)
		if i < 0 {
			return true
		}
		val := string(v)
		line := BackupLine{Type: "kv", Bucket: rest[:i], Key: rest[i+1:], Value: &val}
		if !exp.IsZero() {
			line.ExpiresAt = exp.UnixMilli()
		}
		werr = enc.Encode(line)
		keys++
		return werr == nil
	})
	if err == nil {
		err = werr
	}
	if err != nil {
		return docs, keys, err
	}
	return docs, keys, bw.Flush()
}

// Restore reads a backup written by Backup. With replace set, all existing
// documents and keys are removed first. Everything happens in one transaction:
// if any line is invalid, nothing changes.
func (d *DB) Restore(r io.Reader, replace bool) (docs, keys int, err error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	var lines []BackupLine
	n := 0
	for sc.Scan() {
		n++
		t := strings.TrimSpace(sc.Text())
		if t == "" {
			continue
		}
		var l BackupLine
		if err := json.Unmarshal([]byte(t), &l); err != nil {
			return 0, 0, fmt.Errorf("line %d: %w", n, err)
		}
		switch l.Type {
		case "header":
			if l.Version != 1 {
				return 0, 0, fmt.Errorf("line %d: unsupported backup version %d", n, l.Version)
			}
		case "doc":
			if validName(l.Coll) != nil || len(l.Doc) == 0 {
				return 0, 0, fmt.Errorf("line %d: document needs coll and doc", n)
			}
			lines = append(lines, l)
		case "coll":
			if validName(l.Coll) != nil || !json.Valid(l.Doc) {
				return 0, 0, fmt.Errorf("line %d: collection entry needs coll and metadata", n)
			}
			lines = append(lines, l)
		case "kv":
			if validName(l.Bucket) != nil || l.Value == nil {
				return 0, 0, fmt.Errorf("line %d: key needs bucket and value", n)
			}
			lines = append(lines, l)
		default:
			return 0, 0, fmt.Errorf("line %d: unknown type %q", n, l.Type)
		}
	}
	if err := sc.Err(); err != nil {
		return 0, 0, err
	}
	if n == 0 {
		return 0, 0, errors.New("the backup is empty")
	}
	err = d.Update(func(tx *Tx) error {
		if replace {
			for _, p := range []string{"doc\x00", "kv\x00", "idx\x00", catalogPrefix} {
				for _, k := range tx.st.ScanKeys(p) {
					tx.st.Delete(k)
				}
			}
		}
		for _, l := range lines {
			if l.Type == "coll" {
				tx.st.Put(catalogKey(l.Coll), l.Doc, 0)
				continue
			}
			if l.Type == "doc" {
				doc, err := decodeDoc(l.Doc)
				if err != nil {
					return err
				}
				id, err := idOf(doc)
				if err != nil || id == "" {
					return fmt.Errorf("document in %s has no string _id", l.Coll)
				}
				b, _ := json.Marshal(doc)
				tx.ensureCollection(l.Coll)
				tx.st.Put(docKey(l.Coll, id), b, 0)
				docs++
				continue
			}
			var exp time.Time
			if l.ExpiresAt > 0 {
				exp = time.UnixMilli(l.ExpiresAt)
				if !exp.After(time.Now()) {
					continue // already expired
				}
			}
			tx.st.PutUntil(kvKey(l.Bucket, l.Key), []byte(*l.Value), exp)
			keys++
		}
		done := map[string]bool{}
		for _, l := range lines {
			if (l.Type == "doc" || l.Type == "coll") && !done[l.Coll] {
				done[l.Coll] = true
				delete(tx.idx, l.Coll)
				if err := tx.RebuildIndexes(l.Coll); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return docs, keys, nil
}
