package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeAPI records the Authorization header it got.
func fakeAPI(got *string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*got = r.Header.Get("Authorization") + " " + r.URL.Path
		w.Write([]byte(`{"ok":true}`))
	})
}

func req(h http.Handler, method, path, body string, cookie *http.Cookie, gui bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if gui {
		r.Header.Set("X-DuoDB-GUI", "1")
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestLoginFlow(t *testing.T) {
	var got string
	h := Handler(fakeAPI(&got), Options{Token: "s3cret", Prefix: "/admin"})

	if w := req(h, "GET", "/", "", nil, false); w.Code != 200 || !strings.Contains(w.Body.String(), "DuoDB") {
		t.Fatalf("static: %d", w.Code)
	}
	if w := req(h, "GET", "/server/v1/stats", "", nil, false); w.Code != 403 {
		t.Fatalf("no header: want 403, got %d", w.Code)
	}
	if w := req(h, "GET", "/server/v1/stats", "", nil, true); w.Code != 401 {
		t.Fatalf("no session: want 401, got %d", w.Code)
	}
	if w := req(h, "POST", "/api/connect", `{"host":""}`, nil, true); w.Code != 401 {
		t.Fatalf("connect without token: want 401, got %d", w.Code)
	}
	if w := req(h, "POST", "/api/connect", `{"token":"nope"}`, nil, true); w.Code != 401 {
		t.Fatalf("wrong token: want 401, got %d", w.Code)
	}
	w := req(h, "POST", "/api/connect", `{"token":"s3cret"}`, nil, true)
	if w.Code != 200 {
		t.Fatalf("login: %d %s", w.Code, w.Body)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode || cookies[0].Path != "/admin/" {
		t.Fatalf("cookie: %+v", cookies)
	}
	c := cookies[0]
	if w := req(h, "GET", "/server/v1/stats", "", c, true); w.Code != 200 || got != "Bearer s3cret /v1/stats" {
		t.Fatalf("proxy: %d %q", w.Code, got)
	}
	if w := req(h, "POST", "/api/connect", `{}`, c, true); w.Code != 200 {
		t.Fatalf("session reconnect: %d", w.Code)
	}
	req(h, "POST", "/api/logout", "", c, true)
	if w := req(h, "GET", "/server/v1/stats", "", c, true); w.Code != 401 {
		t.Fatalf("after logout: want 401, got %d", w.Code)
	}
}

func TestNoTokenIsOpen(t *testing.T) {
	var got string
	h := Handler(fakeAPI(&got), Options{Prefix: "/admin"})
	if w := req(h, "POST", "/api/connect", `{}`, nil, true); w.Code != 200 {
		t.Fatalf("connect: %d", w.Code)
	}
	r := httptest.NewRequest("GET", "/server/v1/stats", nil)
	r.Header.Set("X-DuoDB-GUI", "1")
	r.Header.Set("Authorization", "Bearer forged")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || got != " /v1/stats" {
		t.Fatalf("proxy: %d %q", w.Code, got)
	}
	if w := req(h, "GET", "/api/settings", "", nil, true); !strings.Contains(w.Body.String(), `"mode":"web"`) {
		t.Fatalf("settings: %s", w.Body)
	}
}
