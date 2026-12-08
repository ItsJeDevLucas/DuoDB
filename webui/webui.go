// Package webui serves the DuoDB web admin panel.
//
// The files in ui/ are the same as the desktop client's (duodb-client,
// cmd/duodb-gui/ui). The page notices it runs here through /api/settings
// ("mode": "web") and then keeps its options in the browser and logs in with
// the server's auth token instead of picking a server.
//
// Keep ui/ in sync with the client: scripts/sync-webui copies it over.
package webui

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"
)

//go:embed ui
var files embed.FS

const (
	cookieName = "duodb_admin"
	sessionTTL = 12 * time.Hour
	maxSession = 1000
)

// Options configures Handler.
type Options struct {
	Token       string // the server's auth token; empty means no login
	Version     string
	AllowImport bool
	Prefix      string // where the panel is mounted, e.g. "/admin"
}

type panel struct {
	api  http.Handler
	opts Options

	mu       sync.Mutex
	sessions map[string]time.Time // session id -> expiry
}

// Handler serves the admin panel. Mount it at opts.Prefix with
// http.StripPrefix. api is the /v1 API handler; the panel calls it in-process
// with the token added, so the token never reaches the browser.
func Handler(api http.Handler, opts Options) http.Handler {
	p := &panel{api: api, opts: opts, sessions: map[string]time.Time{}}
	ui, _ := fs.Sub(files, "ui")
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.FS(ui)))
	mux.HandleFunc("GET /api/settings", p.settings)
	mux.HandleFunc("POST /api/connect", p.login)
	mux.HandleFunc("POST /api/logout", p.logout)
	mux.HandleFunc("/server/", p.proxy)
	return p.secure(mux)
}

// secure adds browser hardening headers and requires the custom header on
// every API call: a page on another site cannot send it without a CORS
// preflight, which this server never approves. With the SameSite=Strict
// cookie, that blocks cross-site requests.
func (p *panel) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		if (strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/server/")) && r.Header.Get("X-DuoDB-GUI") != "1" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (p *panel) settings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"mode":     "web",
		"version":  p.opts.Version,
		"host":     "",
		"hasToken": false,
		"login":    p.opts.Token != "",
		"import":   p.opts.AllowImport,
	})
}

// authed reports whether r carries a live session, or no login is needed.
func (p *panel) authed(r *http.Request) bool {
	if p.opts.Token == "" {
		return true
	}
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	exp, ok := p.sessions[c.Value]
	if !ok || time.Now().After(exp) {
		delete(p.sessions, c.Value)
		return false
	}
	p.sessions[c.Value] = time.Now().Add(sessionTTL)
	return true
}

func (p *panel) login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token *string `json:"token"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in)
	ok := p.authed(r)
	if !ok && in.Token != nil {
		if subtle.ConstantTimeCompare([]byte(*in.Token), []byte(p.opts.Token)) == 1 {
			p.newSession(w, r)
			ok = true
		} else {
			time.Sleep(700 * time.Millisecond) // slow down guessing
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Wrong token. Use server.http.auth_token from duodb.toml."})
			return
		}
	}
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Log in with the server's auth token."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"version": p.opts.Version, "host": "http://" + r.Host})
}

func (p *panel) newSession(w http.ResponseWriter, r *http.Request) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	id := hex.EncodeToString(b)
	now := time.Now()
	p.mu.Lock()
	if len(p.sessions) >= maxSession {
		for k, exp := range p.sessions {
			if now.After(exp) {
				delete(p.sessions, k)
			}
		}
		if len(p.sessions) >= maxSession { // still full: drop the oldest
			var oldK string
			var oldT time.Time
			for k, exp := range p.sessions {
				if oldK == "" || exp.Before(oldT) {
					oldK, oldT = k, exp
				}
			}
			delete(p.sessions, oldK)
		}
	}
	p.sessions[id] = now.Add(sessionTTL)
	p.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: id, Path: p.opts.Prefix + "/",
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil,
	})
}

func (p *panel) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		p.mu.Lock()
		delete(p.sessions, c.Value)
		p.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: p.opts.Prefix + "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// proxy hands /server/v1/... to the API, in-process, with the token added.
func (p *panel) proxy(w http.ResponseWriter, r *http.Request) {
	if !p.authed(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Your session ended. Log in again."})
		return
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path = strings.TrimPrefix(r.URL.Path, "/server")
	if r.URL.RawPath != "" {
		r2.URL.RawPath = strings.TrimPrefix(r.URL.RawPath, "/server")
	}
	r2.RequestURI = ""
	r2.Header.Del("Cookie")
	r2.Header.Del("X-DuoDB-GUI")
	if p.opts.Token != "" {
		r2.Header.Set("Authorization", "Bearer "+p.opts.Token)
	} else {
		r2.Header.Del("Authorization")
	}
	p.api.ServeHTTP(w, r2)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
