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
	cmd.Stderr = output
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

func tunnel(ctx context.Context, cf, addr, dir string) (*process, string, error) {
	cmd := exec.Command(cf, "tunnel", "--no-autoupdate", "--protocol", "http2", "--url", "http://"+addr)
	// Never load a user's personal tunnel credentials or configuration.
	cmd.Env = []string{"HOME=" + dir, "PATH=" + os.Getenv("PATH")}
	cmd.Dir = dir
	reader, writer := io.Pipe()
	urls := make(chan string, 1)
	ready := make(chan bool, 1)
	go func() {
		defer reader.Close()
		re := regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com\b`)
		sc := bufio.NewScanner(reader)
		for sc.Scan() {
			line := sc.Text()
			if u := re.FindString(line); u != "" {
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
		case <-p.done:
			return nil, "", errors.New("cloudflared exited. Check internet access or try desk --local")
		case <-timer.C:
			p.stop()
			return nil, "", errors.New("could not open a Cloudflare Quick Tunnel. Check outbound TCP 7844 or try desk --local")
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
	listener, err := opts.listen()
	if err != nil {
		return err
	}
	defer listener.Close()
	origin := "http://" + strings.TrimSuffix(listener.Addr().String(), ":80")
	var cf *process
	var tunnelExit <-chan struct{}
	if !opts.local {
		cf, origin, err = tunnel(ctx, args[1], listener.Addr().String(), dir)
		if err != nil {
			return err
		}
		defer cf.stop()
		tunnelExit = cf.done
	}
	socket := filepath.Join(dir, "selkies.sock")
	transport := socketClient(socket)
	defer transport.CloseIdleConnections()
	mode, cmd := desktop(args[0], socket, origin, opts.headless)
	server, err := launch(cmd, nil)
	if err != nil {
		return err
	}
	defer server.stop()
	client := http.Client{Transport: transport, Timeout: time.Second}
	for attempt := 0; ; attempt++ {
		select {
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
	httpd := &http.Server{Handler: gateway(origin, token, transport), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second}
	defer httpd.Close()
	srvErr := make(chan error, 1)
	go func() { srvErr <- httpd.Serve(listener) }()
	path := filepath.Join(root, "control.sock")
	os.Remove(path)
	ctl, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer ctl.Close()
	link := origin + "/#" + token
	if opts.local {
		mode += " | " + listener.Addr().String()
	}
	go func() {
		for {
			conn, err := ctl.Accept()
			if err != nil {
				return
			}
			conn.SetDeadline(time.Now().Add(2 * time.Second))
			var action string
			fmt.Fscanln(conn, &action)
			switch action {
			case "linktrue", "linkfalse":
				if action != "link"+fmt.Sprint(opts.local) {
					fmt.Fprintln(conn, "A session is already running in another mode. Run desk stop before switching.")
				} else {
					fmt.Fprintln(conn, link)
				}
			case "status":
				fmt.Fprintf(conn, "Desk is running | %s | %s | %d MiB RSS\n", mode, time.Since(started).Round(time.Second), memory(os.Getpid(), server, cf))
			case "stop":
				fmt.Fprintln(conn, "Stopping Desk...")
				cancel()
			}
			conn.Close()
		}
	}()
	if !opts.local {
		if !reachable(ctx, origin) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			fmt.Fprintln(os.Stderr, "Tunnel registered, but DNS or HTTPS is still unavailable here. Retry the link shortly.")
		}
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
		return errors.New("cloudflared exited")
	case err := <-srvErr:
		return err
	}
}

// Wait for Quick Tunnel DNS propagation. The probe never sends the access key.
func reachable(parent context.Context, origin string) bool {
	ctx, cancel := context.WithTimeout(parent, 120*time.Second)
	defer cancel()
	client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	nextNotice := time.Now().Add(8 * time.Second)
	for {
		if time.Now().After(nextNotice) {
			fmt.Fprintln(os.Stderr, "Waiting for the new HTTPS address to resolve...")
			nextNotice = time.Now().Add(25 * time.Second)
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(2 * time.Second):
		}
		req, err := http.NewRequestWithContext(ctx, "GET", origin+"/api/status", nil)
		if err != nil {
			return false
		}
		res, err := client.Do(req)
		if err != nil {
			continue
		}
		res.Body.Close()
		if res.StatusCode == http.StatusUnauthorized {
			return true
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
