package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func unixDial(path string) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}
}

type process struct {
	pid  int
	done chan struct{}
}

func launch(cmd *exec.Cmd, output io.Writer) (*process, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout = output
	if cmd.Stderr == nil {
		cmd.Stderr = output
	}
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &process{cmd.Process.Pid, make(chan struct{})}
	go func() { cmd.Wait(); close(p.done) }()
	return p, nil
}

func (p *process) stop() {
	if p == nil {
		return
	}
	syscall.Kill(-p.pid, syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
	}
	syscall.Kill(-p.pid, syscall.SIGKILL)
}

// Quick Tunnel addresses use either name.trycloudflare.com or a zoned
// hostname such as name.z1.trycloudflare.com. Match a complete log field.
var quickURL = regexp.MustCompile(`^https://(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+trycloudflare\.com$`)

func quickOrigin(line string) string {
	for _, field := range strings.Fields(line) {
		u := strings.TrimSuffix(field, "/")
		if len(u) <= len("https://")+253 && quickURL.MatchString(u) {
			return u
		}
	}
	return ""
}

var quickRateLimit = regexp.MustCompile(`(?i)\b(?:too many requests|(?:http(?:/[0-9.]+)?|status(?:[ _-]?code)?|response(?: code)?|code)[^[:alnum:]]{1,8}429)\b`)
var errRateLimited = errors.New("Cloudflare rate limit (HTTP 429). Wait before trying again or use desk --local with SSH")

func tunnel(ctx context.Context, cf, addr, dir string) (*process, string, error) {
	cmd := exec.Command(cf, "tunnel", "--no-autoupdate", "--protocol", "http2", "--url", "http://"+addr)
	// Never load a user's personal tunnel credentials or configuration.
	cmd.Env = []string{"HOME=" + dir, "PATH=" + os.Getenv("PATH")}
	cmd.Dir = dir
	reader, writer := io.Pipe()
	urls := make(chan string, 1)
	ready := make(chan bool, 1)
	failure := make(chan error, 1)
	go func() {
		defer reader.Close()

		sc := bufio.NewScanner(reader)
		for sc.Scan() {
			line := sc.Text()
			if quickRateLimit.MatchString(line) {
				failure <- errRateLimited
				return
			}
			if u := quickOrigin(line); u != "" {
				select {
				case urls <- u:
				default:
				}
			}
			if strings.Contains(line, "Registered tunnel connection") {
				select {
				case ready <- true:
				default:
				}
			}
		}
		// Wait for the final log line, which may arrive after cmd.Wait.
		failure <- errors.New("cloudflared exited before registration")
	}()
	p, err := launch(cmd, writer)
	if err != nil {
		writer.Close()
		return nil, "", err
	}
	go func() { <-p.done; writer.Close() }()
	timer := time.NewTimer(55 * time.Second)
	defer timer.Stop()
	url := ""
	registered := false
	for url == "" || !registered {
		select {
		case url = <-urls:
		case registered = <-ready:
		case <-ctx.Done():
			p.stop()
			return nil, "", ctx.Err()
		case err := <-failure:
			select {
			case <-p.done:
			default:
				p.stop()
			}
			return nil, "", err
		case <-timer.C:
			p.stop()
			return nil, "", errors.New("registration timed out. Check outbound TCP 7844")
		}
	}
	return p, url, nil
}

func serve(root string, args []string) error {
	lockfile, err := lock(root)
	if err != nil {
		return err
	}
	defer lockfile.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "desk-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	opts, err := parseLaunch(args[2:])
	if err != nil {
		return err
	}
	opts = opts.withDefaults()
	listener, err := opts.listen()
	if err != nil {
		return err
	}
	defer listener.Close()
	origin := "http://" + strings.TrimSuffix(listener.Addr().String(), ":80")
	var cf *process
	var tunnelExit <-chan struct{}

	// Keep stop available while DNS propagates. Closing ready publishes the
	// link and process state to the control socket and the HTTPS handler.
	ready := make(chan struct{})
	var link, mode string
	var server *process
	path := filepath.Join(root, "control.sock")
	os.Remove(path)
	ctl, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer ctl.Close()
	go func() {
		for {
			conn, err := ctl.Accept()
			if err != nil {
				return
			}
			conn.SetDeadline(time.Now().Add(2 * time.Second))
			var action string
			fmt.Fscanln(conn, &action)
			if action == "stop" {
				fmt.Fprintln(conn, "Stopping Desk...")
				cancel()
				conn.Close()
				return
			}
			select {
			case <-ready:
			default:
				fmt.Fprintln(conn, starting)
				conn.Close()
				continue
			}
			switch {
			case strings.HasPrefix(action, "link"):
				if !opts.acceptsLink(action) {
					fmt.Fprintln(conn, settingsConflict)
				} else {
					fmt.Fprintln(conn, link)
				}
			case action == "status":
				fmt.Fprintf(conn, "Desk is running | %s | %s | %d MiB RSS\n", mode, time.Since(started).Round(time.Second), memory(os.Getpid(), server, cf))
			}
			conn.Close()
		}
	}()

	var gate http.Handler
	probe := tunnelProbe{path: "/desk-ready/" + secret(), answer: secret()}
	httpd := &http.Server{ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-ready:
				gate.ServeHTTP(w, r)
			default:
				probe.ServeHTTP(w, r)
			}
		})}
	if opts.publicURL != "" {
		httpd.Handler = publishedHandler(opts.publicURL, listener.Addr().String(), httpd.Handler)
	}
	defer httpd.Close()
	srvErr := make(chan error, 1)
	go func() { srvErr <- httpd.Serve(listener) }()
	if opts.publicURL != "" {
		origin = opts.publicURL
		if err := probe.wait(ctx, origin, nil, false, 2*time.Second); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("cannot verify --public-url %s: %w. Check that the provider forwards to %s with the correct Host or HTTPS forwarding headers", origin, err, listener.Addr())
		}
	} else if !opts.local {
		if opts.localhostRun {
			cf, origin, err = probe.localhostRun(ctx, listener.Addr().String(), dir)
		} else {
			cf, origin, err = probe.connect(ctx, args[1], listener.Addr().String(), dir, time.Second)
		}
		if err != nil {
			return err
		}
		defer cf.stop()
		tunnelExit = cf.done
	}
	socket := filepath.Join(dir, "selkies.sock")
	transport := socketClient(socket)
	defer transport.CloseIdleConnections()
	mode, cmd := desktop(args[0], socket, origin, opts)
	server, err = launch(cmd, nil)
	if err != nil {
		return err
	}
	defer server.stop()
	client := http.Client{Transport: transport, Timeout: time.Second}
	for attempt := 0; ; attempt++ {
		select {
		case <-tunnelExit:
			return errors.New("tunnel exited during desktop startup")
		case <-server.done:
			return errors.New("Selkies exited. Check for a usable display or try desk --headless on a glibc Linux host")
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
		res, err := client.Get("http://localhost/api/status")
		if err == nil {
			res.Body.Close()
			if res.StatusCode == 200 {
				break
			}
		}
		if attempt >= 120 {
			return errors.New("Selkies did not become ready")
		}
	}
	token := secret()
	gate = sessionGateway(origin, token, transport, opts, mode, cmd.Env)
	link = origin + "/#" + token
	if opts.publicURL != "" {
		mode += " | " + origin + " -> " + listener.Addr().String()
	} else if opts.local {
		mode += " | " + listener.Addr().String()
	}
	mode += fmt.Sprintf(" | %s, target %d fps, GPU %s", opts.quality, opts.fps, opts.gpu)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-tunnelExit:
		return errors.New("tunnel exited during desktop startup")
	case err := <-srvErr:
		return err
	default:
		close(ready)
	}
	fmt.Println("Anyone with this link can control your desktop. Revoke with ~/.local/bin/desk stop")
	if err := opts.printLink(os.Stdout, link); err != nil {
		return err
	}
	os.Stdout.Close()
	os.Stderr.Close()
	select {
	case <-ctx.Done():
		return nil
	case <-server.done:
		return errors.New("Selkies exited")
	case <-tunnelExit:
		return errors.New("desktop tunnel exited")
	case err := <-srvErr:
		return err
	}
}

const starting = "Desk is starting. Retry shortly or run desk stop."

// This challenge is independent of both the access key and login cookie.
// A stale address, a generic 401 or another Desk session cannot satisfy it.
type tunnelProbe struct {
	path, answer string
}

func (p tunnelProbe) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet || r.URL.Path != p.path {
		http.Error(w, "Starting", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("X-Desk-Ready", p.answer)
	w.WriteHeader(http.StatusNoContent)
}

func (p tunnelProbe) connect(ctx context.Context, cf, addr, dir string, backoff time.Duration) (*process, string, error) {
	const attempts = 3
	var err error
	for n := 0; n < attempts; n++ {
		if n > 0 {
			fmt.Fprintf(os.Stderr, "Cloudflare: %v. Retrying tunnel (%d/%d)...\n", err, n+1, attempts)
			select {
			case <-ctx.Done():
				return nil, "", ctx.Err()
			case <-time.After(backoff):
				backoff *= 2
			}
		}
		var proc *process
		var origin string
		proc, origin, err = tunnel(ctx, cf, addr, dir)
		if errors.Is(err, errRateLimited) {
			return nil, "", err
		}
		if err == nil {
			err = p.wait(ctx, origin, proc.done, n+1 < attempts, 2*time.Second)
			if err == nil {
				return proc, origin, nil
			}
			proc.stop()
		}
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
	}
	return nil, "", fmt.Errorf("Cloudflare tunnel failed after %d attempts: %w. Try desk --local with SSH", attempts, err)
}

func (p tunnelProbe) wait(parent context.Context, origin string, exited <-chan struct{}, retryDNS bool, interval time.Duration) error {
	ctx, cancel := context.WithTimeout(parent, 75*time.Second)
	defer cancel()
	client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	notice := time.After(8 * time.Second)
	started := time.Now()
	missingDNS := errors.New("hostname still missing from DNS (NXDOMAIN)")
	noResponse := errors.New("no matching HTTPS response from this desktop")
	failure := noResponse
	for {
		req, err := http.NewRequestWithContext(ctx, "GET", origin+p.path, nil)
		if err != nil {
			return err
		}
		res, err := client.Do(req)
		if err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusNoContent && res.Header.Get("X-Desk-Ready") == p.answer {
				return nil
			}
		}
		// Abandon only a consistently missing name, never a route that
		// already resolved. The last tunnel gets the entire DNS budget.
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			if retryDNS && time.Since(started) >= 6*interval {
				return missingDNS
			}
			failure = missingDNS
		} else if ctx.Err() == nil {
			retryDNS = false
			failure = noResponse
		}
		select {
		case <-ctx.Done():
			return failure
		case <-exited:
			return errors.New("tunnel exited before the desktop was ready")
		case <-notice:
			fmt.Fprintln(os.Stderr, "Waiting for tunnel DNS and HTTPS...")
		case <-time.After(interval):
		}
	}
}

var started = time.Now()

func memory(pid int, processes ...*process) int {
	seen := map[int]bool{}
	pids := []int{pid}
	for _, p := range processes {
		if p != nil {
			pids = append(pids, p.pid)
		}
	}
	total := 0
	for len(pids) > 0 {
		if seen[pids[0]] {
			pids = pids[1:]
			continue
		}
		seen[pids[0]] = true
		base := "/proc/" + strconv.Itoa(pids[0])
		pids = pids[1:]
		data, _ := os.ReadFile(base + "/statm")
		var size, rss int
		fmt.Sscan(string(data), &size, &rss)
		total += rss
		kids, _ := os.ReadFile(base + "/task/" + filepath.Base(base) + "/children")
		for _, k := range strings.Fields(string(kids)) {
			if child, err := strconv.Atoi(k); err == nil {
				pids = append(pids, child)
			}
		}
	}
	return total * os.Getpagesize() >> 20
}
