package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestQuickOrigin(t *testing.T) {
	for _, origin := range []string{
		"https://example-tunnel.trycloudflare.com",
		"https://practice-ultra-democracy-soldier.z1.trycloudflare.com",
		"https://name.z2.us.trycloudflare.com",
	} {
		for _, line := range []string{"INF |  " + origin + "   |", origin + "/"} {
			if got := quickOrigin(line); got != origin {
				t.Errorf("got %q, want %q", got, origin)
			}
		}
	}
	for _, input := range []string{
		"http://bad.trycloudflare.com", "https://trycloudflare.com",
		"https://bad..trycloudflare.com", "https://bad-.trycloudflare.com",
		"https://-bad.trycloudflare.com", "https://bad_z.trycloudflare.com",
		"https://bad.trycloudflare.com.evil.test", "https://other.test/https://bad.trycloudflare.com",
		"https://bad.trycloudflare.com@evil.test", "https://name.trycloudflare.com:8000",
		"https://api.trycloudflare.com/tunnel", "https://" + strings.Repeat("z", 64) + ".trycloudflare.com",
	} {
		if got := quickOrigin(input); got != "" {
			t.Errorf("accepted %q as %q", input, got)
		}
	}
}

func useTransport(t *testing.T, rt roundTrip) {
	t.Helper()
	old := http.DefaultTransport
	http.DefaultTransport = rt
	t.Cleanup(func() { http.DefaultTransport = old })
}

func TestTunnelProbe(t *testing.T) {
	p := tunnelProbe{path: "/desk-ready/" + secret(), answer: secret()}
	for _, mode := range []string{"DNS failure", "generic 401", "redirect", "another session", "correct session"} {
		t.Run(mode, func(t *testing.T) {
			requests := 0
			useTransport(t, func(r *http.Request) (*http.Response, error) {
				requests++
				if r.URL.Path != p.path || r.URL.RawQuery != "" || r.URL.Fragment != "" || len(r.Cookies()) != 0 || r.Header.Get("Authorization") != "" {
					t.Error("unexpected credentials or probe path")
				}
				rec := httptest.NewRecorder()
				switch mode {
				case "DNS failure":
					return nil, errors.New("no such host")
				case "generic 401":
					rec.WriteHeader(401)
				case "redirect":
					http.Redirect(rec, r, "https://other.test/", 302)
				case "another session":
					tunnelProbe{path: p.path, answer: secret()}.ServeHTTP(rec, r)
				default:
					p.ServeHTTP(rec, r)
				}
				return rec.Result(), nil
			})
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
			defer cancel()
			err := p.wait(ctx, "https://example.trycloudflare.com", nil, true, 2*time.Second)
			if mode == "another session" && (err == nil || !strings.Contains(err.Error(), "no matching HTTPS response")) {
				t.Fatalf("wrong diagnostic: %v", err)
			}
			if requests != 1 || (err == nil) != (mode == "correct session") {
				t.Fatalf("requests=%d, err=%v", requests, err)
			}
		})
	}
}

func TestEarlyDNSRetry(t *testing.T) {
	p := tunnelProbe{path: "/ready", answer: "test"}
	for _, tc := range []struct {
		name      string
		retry     bool
		first     error
		wantRetry bool
	}{
		{"persistent NXDOMAIN", true, nil, true},
		{"last attempt", false, nil, false},
		{"previous DNS timeout", true, &net.DNSError{IsTimeout: true}, false},
		{"previous TLS error", true, errors.New("TLS failure"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempts := 0
			useTransport(t, func(r *http.Request) (*http.Response, error) {
				attempts++
				if attempts == 1 && tc.first != nil {
					return nil, tc.first
				}
				if attempts <= 8 {
					return nil, &net.DNSError{IsNotFound: true, Err: "no such host"}
				}
				rec := httptest.NewRecorder()
				p.ServeHTTP(rec, r)
				return rec.Result(), nil
			})
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			err := p.wait(ctx, "https://example.trycloudflare.com", nil, tc.retry, time.Millisecond)
			if tc.wantRetry {
				if err == nil || !strings.Contains(err.Error(), "missing from DNS") || attempts > 8 {
					t.Fatalf("attempts=%d, err=%v", attempts, err)
				}
			} else if err != nil || attempts != 9 {
				t.Fatalf("attempts=%d, err=%v", attempts, err)
			}
		})
	}
}

func testTunnel(t *testing.T, dir, script string) string {
	t.Helper()
	filename := filepath.Join(dir, "cloudflared")
	if err := os.WriteFile(filename, []byte("#!/bin/sh\nset -e\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	return filename
}

func TestTunnelRetry(t *testing.T) {
	dir := t.TempDir()
	cf := testTunnel(t, dir, `
echo started >> attempts
if [ ! -f failed ]; then touch failed; exit 1; fi
echo 'INF | https://second.z1.trycloudflare.com |'
echo 'Registered tunnel connection'
exec sleep 20
`)
	p := tunnelProbe{path: "/ready", answer: secret()}
	useTransport(t, func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, r)
		return rec.Result(), nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	proc, u, err := p.connect(ctx, cf, "127.0.0.1:1234", dir, 0)
	if proc != nil {
		defer proc.stop()
	}
	attempts, _ := os.ReadFile(filepath.Join(dir, "attempts"))
	if err != nil || proc == nil || u != "https://second.z1.trycloudflare.com" || string(attempts) != "started\nstarted\n" {
		t.Fatalf("unexpected retry: %q %q %v", u, attempts, err)
	}
}

func TestTunnelRateLimit(t *testing.T) {
	for _, tc := range []struct{ line, exit string }{
		{"ERR failed to request quick Tunnel: HTTP 429", "exit 1"},
		{"Too Many Requests", "exit 1"},
		{"ERR status_code=429", "exit 1"},
		{"HTTP/2 429", "echo >&2; exec sleep 20"},
	} {
		t.Run(tc.line, func(t *testing.T) {
			dir := t.TempDir()
			cf := testTunnel(t, dir, "echo attempt >> attempts\nprintf '%s' '"+tc.line+" private-data' >&2\n"+tc.exit+"\n")
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			proc, u, err := (tunnelProbe{}).connect(ctx, cf, "127.0.0.1:1234", dir, 0)
			attempts, _ := os.ReadFile(filepath.Join(dir, "attempts"))
			if proc != nil || u != "" || !errors.Is(err, errRateLimited) || strings.Contains(err.Error(), "private-data") || string(attempts) != "attempt\n" {
				t.Fatalf("attempts=%q, err=%v", attempts, err)
			}
		})
	}
}

func TestTunnelRetriesAreBounded(t *testing.T) {
	dir := t.TempDir()
	cf := testTunnel(t, dir, "echo failed >> attempts\nexit 1\n")
	proc, u, err := (tunnelProbe{}).connect(t.Context(), cf, "127.0.0.1:1234", dir, 0)
	attempts, _ := os.ReadFile(filepath.Join(dir, "attempts"))
	if proc != nil || u != "" || err == nil || !strings.Contains(err.Error(), "--local") || strings.Count(string(attempts), "failed") != 3 {
		t.Fatalf("unexpected failure result %q %v %q", u, err, attempts)
	}
}

func TestStopWhileWaitingForDNS(t *testing.T) {
	// Unix socket paths on macOS are limited to 104 bytes.
	dir, err := os.MkdirTemp("/tmp", "desk-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	cf := testTunnel(t, dir, `
echo 'INF | https://example.trycloudflare.com |'
echo 'Registered tunnel connection'
exec sleep 12
`)
	probing := make(chan struct{}, 1)
	useTransport(t, func(*http.Request) (*http.Response, error) {
		select {
		case probing <- struct{}{}:
		default:
		}
		return nil, errors.New("no such host")
	})
	done := make(chan error, 1)
	go func() { done <- serve(dir, []string{"unused", cf}) }()
	select {
	case <-probing:
	case err := <-done:
		t.Fatalf("unexpected exit before probe: %v", err)
	case <-time.After(4 * time.Second):
		t.Fatal("probe did not start")
	}
	for _, act := range []string{"status", "linkfalse", "linktrue"} {
		var buf strings.Builder
		if !control(dir, act, &buf) || strings.TrimSpace(buf.String()) != starting {
			t.Errorf("%s exposed unready session", act)
		}
	}
	var out strings.Builder
	if !control(dir, "stop", &out) {
		t.Error("stop unavailable")
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("unexpected exit: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("tunnel survived stop")
	}
	if _, err := os.Stat(filepath.Join(dir, "control.sock")); !errors.Is(err, os.ErrNotExist) {
		t.Error("stale control socket")
	}
}
