package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStillChannel(t *testing.T) {
	const origin = "https://example.test"
	for _, tc := range []struct {
		quality, mode, display string
		enabled                bool
	}{
		{"text", "X11", ":77", true},
		{"fast", "X11", ":77", false},
		{"balanced", "X11", ":77", false},
		{"text", "Wayland", ":77", false},
		{"text", "X11", "other:77", false},
	} {
		t.Run(tc.quality+"/"+tc.mode+"/"+tc.display, func(t *testing.T) {
			token := secret()
			gate := sessionGateway(origin, token, roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/" {
					t.Fatalf("upstream received %q", r.URL.Path)
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("<head></head>")), Request: r}, nil
			}), launchOptions{quality: tc.quality}, tc.mode, []string{"DISPLAY=" + tc.display})
			var cookie *http.Cookie
			call := func(method, path, from string, want int) *httptest.ResponseRecorder {
				t.Helper()
				r := httptest.NewRequest(method, origin+path, strings.NewReader(token))
				if cookie != nil {
					r.AddCookie(cookie)
				}
				if from != "" {
					r.Header.Set("Origin", from)
				}
				w := httptest.NewRecorder()
				gate.ServeHTTP(w, r)
				if w.Code != want || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
					t.Fatalf("%s %s returned %d, headers %v", method, path, w.Code, w.Header())
				}
				return w
			}
			call("GET", "/desk-tiles", "", 401)
			call("GET", "/desk-still.js", "", 401)
			cookie = call("POST", "/desk-login", origin, 204).Result().Cookies()[0]
			call("GET", "/desk-tiles", "https://elsewhere.test", 403)
			call("POST", "/desk-tiles", origin, 404)
			html := call("GET", "/", "", 200).Body.String()
			if strings.Contains(html, "/desk-still.js") != tc.enabled {
				t.Fatal(html)
			}
			if tc.quality != "balanced" && !strings.Contains(html, `data-quality="`+tc.quality+`"`) {
				t.Fatal(html)
			}
			if tc.enabled {
				call("GET", "/desk-still.js", "", 200)
				call("GET", "/desk-tiles?base=bogus", "", 400)
			} else {
				call("GET", "/desk-still.js", "", 404)
				call("GET", "/desk-tiles", "", 404)
			}
		})
	}
}
