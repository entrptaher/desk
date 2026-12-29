package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestSelkiesBootstrap(t *testing.T) {
	const origin = "https://desk.example"
	const head = `<script>checkURL()</script>`
	const assets = `<link rel="modulepreload" crossorigin href="./assets/vendor-ab.js"><link rel="stylesheet" href="./assets/main-123.css">`
	const body = `</head><body><div id="root"></div><script>window.__SELKIES_DEFER_INITIALIZATION=!0</script>`
	const core = `<script type="module" src="selkies-core.js"></script>`
	const main = `<script type="module" crossorigin src="./assets/main-DY3vM3yW.js"></script>`
	const preload = `<link rel="modulepreload" crossorigin href="./assets/main-DY3vM3yW.js">`
	const end = "</body></html>"
	const upstream = "<html><head>" + head + main + assets + body + core + end
	const want = `<html><head><script src="/desk-fallback.js"></script>` + head + preload + assets + body + core + main + end
	key := secret()
	g := gateway(origin, key, roundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(upstream)), Request: r}, nil
	}))
	login := httptest.NewRequest(http.MethodPost, origin+"/desk-login", strings.NewReader(key))
	login.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	g.ServeHTTP(w, login)
	if w.Code != 204 {
		t.Fatal(w.Code)
	}
	for _, path := range []string{"/", "/index.html", "/other"} {
		r := httptest.NewRequest(http.MethodGet, origin+path, nil)
		r.AddCookie(w.Result().Cookies()[0])
		out := httptest.NewRecorder()
		g.ServeHTTP(out, r)
		expected := want
		if path == "/other" {
			expected = upstream
		}
		if out.Code != 200 || out.Body.String() != expected {
			t.Errorf("%s: unexpected response %d %s", path, out.Code, out.Body.String())
		}
		if path != "/other" && out.Header().Get("Content-Length") != strconv.Itoa(len(want)) {
			t.Errorf("%s: stale response length", path)
		}
	}
	for _, html := range []string{want, main, core, core + main, strings.Replace(upstream, "main-DY3vM3yW.js", "other.js", 1)} {
		if string(orderBootstrap([]byte(html))) != html {
			t.Error("unexpected rewrite of a different or already ordered page")
		}
	}
}
