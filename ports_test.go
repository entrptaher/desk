package main

import (
	"net"
	"strings"
	"testing"
)

func TestLaunchPorts(t *testing.T) {
	for input, want := range map[string]launchOptions{
		"":                               {},
		"--headless":                     {headless: true},
		"--local":                        {local: true},
		"--local --port 9123":            {local: true, port: 9123},
		"--port=9123 --headless --local": {local: true, headless: true, port: 9123},
		"--port 65535 --local":           {local: true, port: 65535},
		"--headless --local --port=1":    {local: true, headless: true, port: 1},
	} {
		if got, err := parseLaunch(strings.Fields(input)); err != nil || got != want {
			t.Errorf("%s: got %+v, %v; want %+v", input, got, err, want)
		}
	}
	for _, input := range []string{
		"--port 9123", "--local --port", "--local --port=", "--port --local",
		"--local --port=0", "--local --port -1", "--local --port 65536",
		"--local --port foo", "--local --port 1.5", "--local --port 1 --port=1",
	} {
		if _, err := parseLaunch(strings.Fields(input)); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
}

func TestLaunchVideo(t *testing.T) {
	for _, input := range []string{
		"--quality", "--quality=", "--quality high", "--quality fast --quality=fast",
		"--fps", "--fps=", "--fps 14", "--fps=121", "--fps 90.5", "--fps 60 --fps 60",
		"--gpu", "--gpu=", "--gpu true", "--gpu -1", "--gpu=1.5", "--gpu 0 --gpu=off",
	} {
		if _, err := parseLaunch(strings.Fields(input)); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
}

func TestReuseVideoSettings(t *testing.T) {
	parse := func(input string) launchOptions {
		t.Helper()
		opts, err := parseLaunch(strings.Fields(input))
		if err != nil {
			t.Fatal(input, err)
		}
		return opts
	}
	for _, route := range []string{"", "--local", "--localhost-run", "--public-url https://desk.example.test:8443"} {
		active := parse(route + " --fps=120 --gpu 0 --quality fast").withDefaults()
		for _, request := range []string{"", "--quality=fast", "--gpu=00", "--fps 120", "--fps 120 --gpu=0 --quality=fast"} {
			if !active.acceptsLink(parse(route + " " + request).linkAction()) {
				t.Errorf("cannot reuse %q with %q", route, request)
			}
		}
		for _, request := range []string{"--quality balanced", "--quality text", "--fps=60", "--gpu auto", "--gpu off", "--gpu 1"} {
			if active.acceptsLink(parse(route + " " + request).linkAction()) {
				t.Errorf("ignored %q on %q", request, route)
			}
		}
	}
	defaults := parse("").withDefaults()
	if !defaults.acceptsLink(parse("--quality balanced --fps 60 --gpu auto").linkAction()) ||
		defaults.acceptsLink(parse("--local --gpu auto").linkAction()) || defaults.acceptsLink("linkfalse|fast") {
		t.Error("failed to match default settings and route")
	}
}

func TestLocalPortCollision(t *testing.T) {
	// If an unrelated program already occupies 8844, leave it alone.
	first, err := (launchOptions{local: true}).listen()
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if ln, err := (launchOptions{local: true, port: 8844}).listen(); err == nil {
		ln.Close()
		t.Fatal("default local mode left port 8844 available")
	}
	second, err := (launchOptions{local: true}).listen()
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	addr := second.Addr().(*net.TCPAddr)
	if !addr.IP.IsLoopback() || addr.Port == 0 || addr.Port == 8844 || first.Addr().String() == addr.String() {
		t.Fatalf("listeners: %s, %s", first.Addr(), addr)
	}
	if ln, err := (launchOptions{local: true, port: addr.Port}).listen(); err == nil {
		ln.Close()
		t.Fatal("explicit busy port silently changed")
	} else if !strings.Contains(err.Error(), "--port") {
		t.Fatal(err)
	}
}

func TestLocalSessionLink(t *testing.T) {
	const link = "http://127.0.0.1:9123/#private"
	for _, port := range []int{0, 9123, 9124} {
		var out strings.Builder
		err := (launchOptions{local: true, port: port}).printLink(&out, link)
		if port == 9124 {
			if err == nil || out.Len() != 0 || strings.Contains(err.Error(), "private") || !strings.Contains(err.Error(), "9123") || !strings.Contains(err.Error(), "9124") {
				t.Fatalf("mismatch leaked or misreported the active session: %v", err)
			}
		} else if err != nil || !strings.Contains(out.String(), "127.0.0.1:9123:127.0.0.1:9123") || !strings.HasSuffix(out.String(), link+"\n") {
			t.Errorf("port %d: failed to report the active port and link", port)
		}
	}
}

func TestCloudflarePort(t *testing.T) {
	opts := launchOptions{}
	listener, err := opts.listen()
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	addr := listener.Addr().(*net.TCPAddr)
	if !addr.IP.IsLoopback() || addr.Port == 0 {
		t.Fatal("Cloudflare listener must use an assigned loopback port")
	}
	var out strings.Builder
	const link = "https://example.trycloudflare.com/#private"
	if err := opts.printLink(&out, link); err != nil || out.String() != link+"\n" {
		t.Fatal("unexpected Cloudflare output")
	}
	out.Reset()
	if err := (launchOptions{local: true}).printLink(&out, link); err == nil || out.Len() != 0 {
		t.Fatal("wrong-mode request must not print an active key")
	}
}
