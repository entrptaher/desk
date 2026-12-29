package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"syscall"
)

const defaultLocalPort = 8844

type launchOptions struct {
	local, headless bool
	port            int // Zero means the user did not specify a port.
}

func parseLaunch(args []string) (launchOptions, error) {
	var opts launchOptions
	for i := 0; i < len(args); i++ {
		name, value, inline := strings.Cut(args[i], "=")
		switch {
		case args[i] == "--local":
			opts.local = true
		case args[i] == "--headless":
			opts.headless = true
		case name == "--port":
			if opts.port != 0 {
				return opts, errors.New("specify --port only once")
			}
			if !inline && i+1 < len(args) {
				i++
				value = args[i]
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
	if opts.port != 0 && !opts.local {
		return opts, errors.New("--port requires --local")
	}
	return opts, nil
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
	if err != nil || u.Host == "" || u.Fragment == "" ||
		(opts.local && (u.Scheme != "http" || u.Hostname() != "127.0.0.1")) || (!opts.local && u.Scheme != "https") {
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
