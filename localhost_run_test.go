package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalhostRunOptions(t *testing.T) {
	opts, err := parseLaunch([]string{"--headless", "--localhost-run"})
	if err != nil || !opts.headless || !opts.localhostRun || opts.local || opts.linkAction() == "linkfalse" || opts.linkAction() == "linktrue" {
		t.Fatalf("bad options: %+v %v", opts, err)
	}
	for _, args := range []string{"--local --localhost-run", "--localhost-run --port 9999", "--port=80 --localhost-run --local"} {
		if _, err := parseLaunch(strings.Fields(args)); err == nil {
			t.Fatalf("accepted %q", args)
		}
	}
	const link = "https://test.app.lhr.life/#key"
	var out strings.Builder
	if err := opts.printLink(&out, link); err != nil || out.String() != link+"\n" {
		t.Fatalf("valid link rejected: %v", err)
	}
	out.Reset()
	if err := (launchOptions{}).printLink(&out, link); err == nil || out.Len() > 0 {
		t.Fatal("default mode disclosed localhost.run link")
	}
	for _, invalid := range []string{"http://test.app.lhr.life/#key", "https://test.trycloudflare.com/#key", "https://bad.app.lhr.life.evil.test/#key", "https://bad.app.lhr.life@evil.test/#key", "https://-bad.app.lhr.life/#key"} {
		if err := opts.printLink(&out, invalid); err == nil || out.Len() > 0 {
			t.Fatal("invalid link disclosed")
		}
	}
}

func fakeSSH(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\nset -eu\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("SSH_AUTH_SOCK", "should-not-forward")
	return dir
}

func TestLocalhostRunRegistration(t *testing.T) {
	dir := fakeSSH(t, `
test -z "${SSH_AUTH_SOCK:-}"
printf '%s\n' "$@" > flags
echo '{"type":"run.localhost.tunnel.registered","data":{"address":"fake.app.lhr.life"}}' >&2
echo 'irrelevant banner'
echo '{"type":"notice","data":{"address":"other.test"}}'
echo '{"type":"run.localhost.tunnel.registered","data":{"address":"b469398061857a.app.lhr.life","qr":"`+strings.Repeat("A", 13000)+`"}}'
echo '{"type":"run.localhost.tunnel.registered","data":{"address":"b469398061857a.app.lhr.life"}}'
while test ! -f rotate; do sleep 0.02; done
echo '{"type":"run.localhost.tunnel.registered","data":{"address":"changed.app.lhr.life"}}'
exec sleep 15
`)
	p := tunnelProbe{path: "/check", answer: "expected"}
	useTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://b469398061857a.app.lhr.life/check" {
			t.Errorf("unexpected route: %v", r.URL)
		}
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, r)
		return rec.Result(), nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	proc, origin, err := p.localhostRun(ctx, "127.0.0.1:9021", dir)
	if err != nil {
		t.Fatal(err)
	}
	defer proc.stop()
	if origin != "https://b469398061857a.app.lhr.life" {
		t.Fatal(origin)
	}
	flags, err := os.ReadFile(filepath.Join(dir, "flags"))
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range []string{"-F\n/dev/null", "StrictHostKeyChecking=yes", "IdentityAgent=none", "IdentityFile=none", "IdentitiesOnly=yes", "UserKnownHostsFile=" + filepath.Join(dir, "known_hosts"), "GlobalKnownHostsFile=/dev/null", "-R\n80:127.0.0.1:9021\nnokey@localhost.run\n--\n--output\njson"} {
		if !strings.Contains(string(flags), arg+"\n") {
			t.Errorf("missing %q", arg)
		}
	}
	key, err := os.ReadFile(filepath.Join(dir, "known_hosts"))
	if err != nil || string(key) != runHostKey {
		t.Fatalf("SSH key mismatch: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rotate"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-proc.done:
	case <-ctx.Done():
		t.Fatal("rotated tunnel still active")
	}
}

func TestLocalhostRunRejectsInvalidRegistration(t *testing.T) {
	dir := fakeSSH(t, `
echo '{"type":"run.localhost.tunnel.registered","data":{"address":"bad.app.lhr.life/secret"}}'
exec sleep 15
`)
	useTransport(t, func(*http.Request) (*http.Response, error) { t.Fatal("unsafe probe"); return nil, nil })
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	proc, origin, err := (tunnelProbe{}).localhostRun(ctx, "127.0.0.1:1234", dir)
	if proc != nil || origin != "" || err == nil || ctx.Err() != nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("bad rejection: %v", err)
	}
}
