package main

import (
	"archive/zip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLinkProtectsDesktop(t *testing.T) {
	const origin = "https://example.test"
	token := secret()
	var reached int
	next := roundTrip(func(r *http.Request) (*http.Response, error) {
		reached++
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Fatal("credential reached the upstream")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("<html><head></head></html>")), Header: make(http.Header), Request: r}, nil
	})
	handler := gateway(origin, token, next)
	do := func(method, path, from, body string, c *http.Cookie, ws bool, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		if from != "" {
			r.Header.Set("Origin", from)
		}
		if c != nil {
			r.AddCookie(c)
		}
		if ws {
			r.Header.Set("Connection", "Upgrade")
			r.Header.Set("Upgrade", "websocket")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d, want %d", method, path, w.Code, want)
		}
		if strings.Contains(w.Body.String(), token) {
			t.Fatal("leaked link token")
		}
		return w
	}
	do("GET", "/", "", "", nil, false, 200)
	do("GET", "/api/status", "", "", nil, false, 401)
	do("GET", "/api/websockets", origin, "", nil, true, 401)
	do("POST", "/desk-login", origin, "bogus", nil, false, 403)
	do("POST", "/desk-login", "https://other.test", token, nil, false, 403)
	do("POST", "/desk-login", "", token, nil, false, 403)
	w := do("POST", "/desk-login", origin, token, nil, false, 204)
	c := w.Result().Cookies()[0]
	if c.Value == token || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
		t.Fatal("invalid session cookie")
	}
	do("GET", "/api/websockets", "https://other.test", "", c, true, 403)
	do("GET", "/api/websockets", "", "", c, true, 403)
	do("POST", "/api/switch", "https://other.test", "", c, false, 403)
	if reached != 0 {
		t.Fatal("unauthorized request reached Selkies")
	}
	view := do("GET", "/", "", "", c, false, 200)
	if !strings.Contains(view.Body.String(), "/desk-fallback.js") {
		t.Fatal("missing fallback script")
	}
	do("POST", "/api/switch", origin, "", c, false, 200)
	handler = gateway(origin, secret(), next)
	do("GET", "/api/status", "", "", c, false, 401)
	do("POST", "/desk-login", origin, token, nil, false, 403)
	if reached != 2 {
		t.Fatal("unexpected upstream calls")
	}
}

func TestExtractIsConfined(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "package.whl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	w, err := z.Create("selkies-" + selVersion + ".data/data/../outside")
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("bad"))
	z.Close()
	f.Close()
	if err = unpack(path, filepath.Join(dir, "install")); err == nil {
		t.Fatal("traversal was accepted")
	}
}

func TestExplicitHeadless(t *testing.T) {
	t.Setenv("DISPLAY", ":1")
	t.Setenv("SELKIES_PORT", "8080")
	t.Setenv("GH_TOKEN", "dummy")
	mode, cmd := desktop("/test/bin/selkies", "/private/desk.sock", "https://example.test", launchOptions{headless: true}.withDefaults())
	if mode != "virtual desktop" || cmd.Args[1] != "session" {
		t.Fatal(mode)
	}
	for _, kv := range cmd.Env {
		if strings.HasPrefix(kv, "DISPLAY=") || strings.HasPrefix(kv, "GH_TOKEN=") || strings.HasPrefix(kv, "SELKIES_PORT=") {
			t.Fatal("unwanted environment passed to session")
		}
	}
}

func TestLocalCookieNames(t *testing.T) {
	cookieName := func(origin string) string {
		t.Helper()
		key := secret()
		r := httptest.NewRequest("POST", origin+"/desk-login", strings.NewReader(key))
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		gateway(origin, key, nil).ServeHTTP(w, r)
		cookies := w.Result().Cookies()
		if w.Code != http.StatusNoContent || len(cookies) != 1 {
			t.Fatalf("login failed for %s", origin)
		}
		return cookies[0].Name
	}
	if cookieName("http://127.0.0.1:8844") == cookieName("http://127.0.0.1:9123") {
		t.Fatal("sessions on separate ports would overwrite each other's cookies")
	}
	if cookieName("https://example.test") != "__Host-desk" {
		t.Fatal("HTTPS cookie name changed")
	}
}
