package main

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

//go:embed login.html
var loginHTML []byte

//go:embed fallback.js
var fallback []byte

//go:embed still.js
var stillJS []byte

func secret() string {
	b := make([]byte, 24)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func equal(a, b string) bool {
	return b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// Selkies 2.3.2 starts its UI timeout before the core module has loaded.
// Fetch main in parallel, but execute it after the inline initialization
// flag and the deferred core script. Leave unfamiliar HTML untouched.
var mainModule = regexp.MustCompile(`<script type="module" crossorigin src="(\./assets/main-[a-zA-Z0-9_-]+\.js)"></script>`)

func orderBootstrap(html []byte) []byte {
	core := []byte(`<script type="module" src="selkies-core.js"></script>`)
	i := bytes.Index(html, core)
	if i < 0 {
		return html
	}
	main := mainModule.FindSubmatch(html[:i])
	if main == nil {
		return html
	}
	preload := []byte(`<link rel="modulepreload" crossorigin href="` + string(main[1]) + `">`)
	html = bytes.Replace(html, core, append(core, main[0]...), 1)
	return bytes.Replace(html, main[0], preload, 1)
}

// The private Unix socket is the only listener Selkies opens. The tunnel
// reaches this handler, which checks the session before any upgrade or API.
func gateway(origin, token string, backend http.RoundTripper) http.Handler {
	return sessionGateway(origin, token, backend, launchOptions{}, "", nil)
}

func sessionGateway(origin, token string, backend http.RoundTripper, opts launchOptions, mode string, env []string) http.Handler {
	var tiles http.Handler
	if opts.quality == "text" && mode == "X11" {
		for _, item := range env {
			if display, ok := strings.CutPrefix(item, "DISPLAY="); ok && localDisplay.MatchString(display) {
				tiles = newTileHandler(display)
				break
			}
		}
	}
	script := `<head><script src="/desk-fallback.js"`
	if opts.quality == "text" || opts.quality == "fast" {
		script += ` data-quality="` + opts.quality + `"`
	}
	script += `></script>`
	if tiles != nil {
		script += `<script defer src="/desk-still.js"></script>`
	}
	u, _ := url.Parse(origin)
	secure := u.Scheme == "https"
	name := "__Host-desk"
	if !secure {
		// Cookies for one host share a namespace across ports.
		name = "desk_local_" + localPort(u)
	}
	session := secret()
	proxy := &httputil.ReverseProxy{
		Transport: backend,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme = "http"
			p.Out.URL.Host = "localhost"
			p.Out.Host = u.Host
			p.Out.Header.Del("Cookie")
			p.Out.Header.Del("Authorization")
			if p.Out.URL.Path == "/" || p.Out.URL.Path == "/index.html" {
				p.Out.Header.Set("Accept-Encoding", "identity")
				p.Out.Header.Del("If-None-Match")
				p.Out.Header.Del("If-Modified-Since")
				p.Out.Header.Del("Range")
			}
		},
		ModifyResponse: func(r *http.Response) error {
			r.Header.Del("Set-Cookie")
			r.Header.Set("Cache-Control", "private, no-store")
			if r.StatusCode != 200 || (r.Request.URL.Path != "/" && r.Request.URL.Path != "/index.html") {
				return nil
			}
			defer r.Body.Close()
			b, err := io.ReadAll(r.Body)
			if err != nil {
				return err
			}
			b = bytes.Replace(orderBootstrap(b), []byte("<head>"), []byte(script), 1)
			r.Body = io.NopCloser(bytes.NewReader(b))
			r.ContentLength = int64(len(b))
			r.Header.Set("Content-Length", strconv.Itoa(len(b)))
			r.Header.Del("ETag")
			return nil
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		from := r.Header.Get("Origin")
		upgrade := r.Header.Get("Upgrade") != ""
		if r.Host != u.Host || (from != "" && from != origin) || ((upgrade || r.Method != "GET" && r.Method != "HEAD") && from != origin) {
			http.Error(w, "Forbidden", 403)
			return
		}
		if r.URL.Path == "/desk-login" && r.Method == "POST" {
			b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128))
			if err != nil || !equal(string(b), token) {
				http.Error(w, "Invalid link", 403)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: name, Value: session, Path: "/", Secure: secure, HttpOnly: true, SameSite: http.SameSiteStrictMode})
			w.WriteHeader(http.StatusNoContent)
			return
		}
		c, err := r.Cookie(name)
		if err != nil || !equal(c.Value, session) {
			if r.URL.Path == "/" && r.Method == "GET" && !upgrade {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'")
				w.Write(loginHTML)
				return
			}
			http.Error(w, "Private desktop", 401)
			return
		}
		if r.URL.Path == "/desk-fallback.js" {
			w.Header().Set("Content-Type", "text/javascript")
			w.Write(fallback)
			return
		}
		switch r.URL.Path {
		case "/desk-still.js", "/desk-tiles":
			if tiles == nil || r.Method != http.MethodGet || upgrade {
				http.NotFound(w, r)
				return
			}
			if r.URL.Path == "/desk-still.js" {
				w.Header().Set("Content-Type", "text/javascript")
				w.Write(stillJS)
				return
			}
			tiles.ServeHTTP(w, r)
			return
		}
		proxy.ServeHTTP(w, r)
	})
}
