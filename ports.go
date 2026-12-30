package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

const defaultLocalPort = 8844

type launchOptions struct {
	local, headless, localhostRun bool
	publicURL                     string
	port                          int // Zero means the user did not specify a port.
	quality, gpu                  string
	fps                           int
}

// Keep omitted settings distinct until we know this is a new session.
func (opts launchOptions) withDefaults() launchOptions {
	opts.quality = cmp.Or(opts.quality, "balanced")
	opts.fps = cmp.Or(opts.fps, 60)
	opts.gpu = cmp.Or(opts.gpu, "auto")
	return opts
}

// A published port must have a browser origin, not a path or a login URL.
var publishedOrigin = regexp.MustCompile(`^https://((?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?)(?::([0-9]{1,5}))?/?$`)

func parsePublicURL(value string) (string, error) {
	parts := publishedOrigin.FindStringSubmatch(strings.ToLower(value))
	if parts == nil || len(parts[1]) > 253 || strings.HasSuffix(parts[1], ".localhost") {
		return "", errors.New("--public-url requires a bare HTTPS origin such as https://desk.example.com")
	}
	origin := "https://" + parts[1]
	if parts[2] != "" {
		n, err := strconv.ParseUint(parts[2], 10, 16)
		if err != nil || n == 0 {
			return "", errors.New("invalid HTTPS port in --public-url")
		}
		if n != 443 {
			origin += ":" + strconv.Itoa(int(n))
		}
	}
	return origin, nil
}

func parseLaunch(args []string) (launchOptions, error) {
	var opts launchOptions
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--localhost-run":
			opts.localhostRun = true
			continue
		case "--local":
			opts.local = true
			continue
		case "--headless":
			opts.headless = true
			continue
		}
		name, value, inline := strings.Cut(args[i], "=")
		if !inline && i+1 < len(args) {
			i++
			value = args[i]
		}
		switch name {
		case "--quality":
			if opts.quality != "" || (value != "balanced" && value != "fast" && value != "text") {
				return opts, errors.New("specify --quality once: balanced, fast or text")
			}
			opts.quality = value
		case "--fps":
			n, err := strconv.ParseUint(value, 10, 8)
			if opts.fps != 0 || err != nil || n < 15 || n > 120 {
				return opts, errors.New("specify --fps once with an integer from 15 to 120")
			}
			opts.fps = int(n)
		case "--gpu":
			if opts.gpu != "" {
				return opts, errors.New("specify --gpu only once")
			}
			if value != "auto" && value != "off" {
				n, err := strconv.ParseUint(value, 10, 16)
				if err != nil {
					return opts, errors.New("--gpu requires auto, off or a nonnegative index")
				}
				value = strconv.Itoa(int(n))
			}
			opts.gpu = value
		case "--public-url":
			if opts.publicURL != "" {
				return opts, errors.New("specify --public-url only once")
			}
			origin, err := parsePublicURL(value)
			if err != nil {
				return opts, err
			}
			opts.publicURL = origin
		case "--port":
			if opts.port != 0 {
				return opts, errors.New("specify --port only once")
			}
			n, err := strconv.ParseUint(value, 10, 16)
			if err != nil || n == 0 {
				return opts, errors.New("--port requires a number from 1 to 65535")
			}
			opts.port = int(n)
		default:
			return opts, errors.New(usage)
		}
	}
	if opts.publicURL != "" {
		if opts.local || opts.localhostRun {
			return opts, errors.New("--public-url cannot be combined with --local or --localhost-run")
		}
		// The provider has already published a specific port. Never select a different one.
		if opts.port == 0 {
			opts.port = defaultLocalPort
		}
		return opts, nil
	}
	if opts.localhostRun && (opts.local || opts.port != 0) {
		return opts, errors.New("--localhost-run cannot be combined with --local or --port")
	}
	if opts.port != 0 && !opts.local {
		return opts, errors.New("--port requires --local or --public-url")
	}
	return opts, nil
}

func (opts launchOptions) linkAction() string {
	route := opts.linkRoute()
	if opts.quality == "" && opts.fps == 0 && opts.gpu == "" {
		return route
	}
	return fmt.Sprintf("%s|%s|%d|%s", route, opts.quality, opts.fps, opts.gpu)
}

const settingsConflict = "Desk is already running with different settings. Run desk stop before changing settings."

// Old clients send only the route. Each omitted flag accepts the active value.
func (opts launchOptions) acceptsLink(action string) bool {
	route, settings, specified := strings.Cut(action, "|")
	if route != opts.linkRoute() {
		return false
	}
	if !specified {
		return true
	}
	fields := strings.Split(settings, "|")
	return len(fields) == 3 &&
		(fields[0] == "" || fields[0] == opts.quality) &&
		(fields[1] == "0" || fields[1] == strconv.Itoa(opts.fps)) &&
		(fields[2] == "" || fields[2] == opts.gpu)
}

func (opts launchOptions) linkRoute() string {
	if opts.publicURL != "" {
		return "linkpublic:" + strconv.Itoa(opts.port) + ":" + opts.publicURL
	}
	if opts.localhostRun {
		return "linkrun"
	}
	return "link" + fmt.Sprint(opts.local)
}

func (opts launchOptions) listen() (net.Listener, error) {
	port := opts.port
	if opts.local && port == 0 {
		port = defaultLocalPort
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if !opts.local || !errors.Is(err, syscall.EADDRINUSE) {
		return ln, err
	}
	if opts.port != 0 {
		return nil, fmt.Errorf("127.0.0.1:%d is in use. Choose another --port or omit --port for automatic selection", port)
	}
	return net.Listen("tcp4", "127.0.0.1:0")
}

// Browsers omit the default HTTP port from the Host and Origin headers.
func localPort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	return "80"
}

// Validate the reply before printing any part of a live session's private key.
// Older sessions also return the complete link over the private control socket.
func (opts launchOptions) printLink(out io.Writer, link string) error {
	u, err := url.Parse(link)
	if err != nil || u.Host == "" || u.Fragment == "" || u.User != nil ||
		(opts.publicURL != "" && !strings.HasPrefix(link, opts.publicURL+"/#")) ||
		(opts.local && (u.Scheme != "http" || u.Hostname() != "127.0.0.1")) || (!opts.local && opts.publicURL == "" && (u.Scheme != "https" || runHost.MatchString(u.Host) != opts.localhostRun)) {
		return errors.New("a session is already running in another mode. Run desk stop before switching")
	}
	if opts.local {
		port := localPort(u)
		if opts.port != 0 && port != strconv.Itoa(opts.port) {
			return fmt.Errorf("Desk is already running on port %s, requested %d. Run desk --local to reuse it or desk stop to switch ports", port, opts.port)
		}
		if port != strconv.Itoa(defaultLocalPort) || opts.port != 0 {
			fmt.Fprintf(out, "Forward this port over SSH: ssh -N -L 127.0.0.1:%[1]s:127.0.0.1:%[1]s user@host\n", port)
		}
	}
	_, err = fmt.Fprintln(out, link)
	return err
}
