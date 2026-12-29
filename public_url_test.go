package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestPublicURL(t *testing.T) {
	const origin = "https://desk.example.test"
	opts, err := parseLaunch([]string{"--public-url", "https://DESK.example.test:443/"})
	if err != nil || opts.publicURL != origin || opts.port != 8844 || opts.local || opts.localhostRun {
		t.Fatal(opts, err)
	}
	alt, err := parseLaunch([]string{"--headless", "--port=37761", "--public-url=" + origin + ":8443"})
	if err != nil || !alt.headless || alt.publicURL != origin+":8443" || alt.port != 37761 {
		t.Fatal(alt, err)
	}
	for _, s := range []string{
		"http://desk.example.test", "https://desk", "https://localhost", "https://abc.localhost", "https://127.0.0.1", "https://[::1]",
		origin + "/path", origin + "/%2F", origin + "#token", origin + "?", origin + "/#", origin + "?secret",
		"https://user@desk.example.test", "https://desk..test", "https://-desk.example", "https://desk.example-", origin + ":0", origin + ":65536",
	} {
		if _, err := parseLaunch([]string{"--public-url", s}); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	for _, s := range []string{"--local", "--localhost-run", "--public-url=" + origin} {
		if _, err := parseLaunch([]string{s, "--public-url", origin}); err == nil {
			t.Errorf("accepted %q combination", s)
		}
	}
	var out strings.Builder
	if err := opts.printLink(&out, origin+"/#secret"); err != nil || out.String() != origin+"/#secret\n" {
		t.Fatal("valid URL rejected")
	}
	out.Reset()
	for _, s := range []string{origin + ":8443/#secret", origin + ".other.test/#secret", origin + "/other#secret", "https://evil.test@desk.example.test/#secret"} {
		if err := opts.printLink(&out, s); err == nil || out.Len() != 0 || strings.Contains(err.Error(), "secret") {
			t.Error("wrong origin or leaked link")
		}
	}
	other := opts
	other.port++
	if opts.linkAction() == other.linkAction() || opts.linkAction() == (launchOptions{}).linkAction() {
		t.Error("session reuse would cross modes or ports")
	}
}

func TestPublishedPortCannotChange(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	opts, err := parseLaunch([]string{"--public-url=https://desk.example.test", "--port", strconv.Itoa(port)})
	if err != nil {
		t.Fatal(err)
	}
	if other, err := opts.listen(); err == nil {
		other.Close()
		t.Fatal("switched away from published port")
	}
}

func TestPublishedProxy(t *testing.T) {
	const host = "37761-example.instabox.tech"
	const origin = "https://" + host
	const local = "127.0.0.1:37761"
	protected := gateway(origin, "testkey", roundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected upstream request")
		return nil, nil
	}))
	h := publishedHandler(origin, local, protected)
	for name, alter := range map[string]func(*http.Request){
		"original host": func(r *http.Request) {
			r.Host = host
			r.Header.Del("X-Forwarded-Host")
			r.Header.Del("X-Forwarded-Proto")
		},
		"forwarded":          func(r *http.Request) {},
		"peer":               func(r *http.Request) { r.RemoteAddr = "127.0.0.2:54321" },
		"port":               func(r *http.Request) { r.Host = "127.0.0.1:8844" },
		"untrusted host":     func(r *http.Request) { r.Host = "attacker.test" },
		"mismatched origin":  func(r *http.Request) { r.Header.Set("Origin", "https://evil.test") },
		"wrong target":       func(r *http.Request) { r.Header.Set("X-Forwarded-Host", "other.instabox.tech") },
		"missing protocol":   func(r *http.Request) { r.Header.Del("X-Forwarded-Proto") },
		"wrong protocol":     func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "http") },
		"multiple targets":   func(r *http.Request) { r.Header.Add("X-Forwarded-Host", host) },
		"multiple protocols": func(r *http.Request) { r.Header.Add("X-Forwarded-Proto", "http") },
	} {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "http://"+local+"/desk-login", strings.NewReader("testkey"))
			r.RemoteAddr = "127.0.0.1:54321"
			r.Header.Set("Origin", origin)
			r.Header.Set("X-Forwarded-Host", host)
			r.Header.Set("X-Forwarded-Proto", "https")
			alter(r)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			cookies := w.Result().Cookies()
			if name == "forwarded" || name == "original host" {
				if w.Code != 204 || len(cookies) != 1 || cookies[0].Name != "__Host-desk" || !cookies[0].Secure || !cookies[0].HttpOnly {
					t.Fatalf("unusable login: %d", w.Code)
				}
			} else if w.Code != 403 || len(cookies) != 0 {
				t.Fatalf("unexpected acceptance: %d", w.Code)
			}
		})
	}
}
