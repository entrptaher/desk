// Desk starts a temporary, authenticated browser session for a Linux desktop.
package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const usage = `desk [--headless] [--local [--port N] | --localhost-run | --public-url URL [--port N]]
     [--quality balanced|fast|text] [--fps N] [--gpu auto|off|N]
                              Open a desktop or print its active link
--quality MODE                balanced (default), fast for motion, text for crisp stills
--fps N                       Target frame rate (15-120, default 60)
--gpu auto|off|N              Auto-select hardware (default), force CPU, or pick an encoder GPU
--local                       Use 127.0.0.1:8844 or a free port if busy
--localhost-run               Use the localhost.run SSH tunnel instead of Cloudflare
--public-url URL              Use an existing HTTPS route to 127.0.0.1:8844 or --port N
--port N                      Require local port N (1-65535)
desk status                   Show the session and memory use
desk stop                     End the session and invalidate the link
desk remove                   Stop and remove Desk and its downloads`

func main() {
	syscall.Umask(0077)
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "desk:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if runtime.GOOS != "linux" || wheels[runtime.GOARCH].url == "" {
		return errors.New("requires Linux x86_64 or ARM64")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	root := filepath.Join(home, ".local/share/desk")
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("%s must be a private directory (0700)", root)
	}
	if len(args) > 0 && args[0] == "_run" {
		if len(args) < 3 {
			return errors.New(usage)
		}
		return serve(root, args[1:])
	}
	if len(args) == 1 {
		switch args[0] {
		case "-h", "--help", "help":
			fmt.Println(usage)
			return nil
		case "status":
			if !control(root, "status", os.Stdout) {
				fmt.Println("Desk is stopped.")
			}
			return nil
		case "stop", "remove":
			control(root, "stop", os.Stdout)
			// Wait for both process groups and all their open sessions to exit.
			for i := 0; ; i++ {
				f, err := lock(root)
				if err == nil {
					f.Close()
					break
				}
				if i == 120 {
					return errors.New("still starting or stopping. Retry desk stop")
				}
				time.Sleep(100 * time.Millisecond)
			}
			fmt.Println("Desk stopped.")
			if args[0] == "stop" {
				return nil
			}
			return remove(root, home)
		}
	}
	opts, err := parseLaunch(args)
	if err != nil {
		return err
	}
	var reply strings.Builder
	if control(root, opts.linkAction(), &reply) {
		link := strings.TrimSpace(reply.String())
		if link == starting {
			return errors.New(starting)
		}
		if link == settingsConflict {
			return errors.New(settingsConflict)
		}
		return opts.printLink(os.Stdout, link)
	}
	bin, cf, err := setup(root, opts.local || opts.localhostRun || opts.publicURL != "")
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(self, append([]string{"_run", bin, cf}, args...)...)
	cmd.Dir = root
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = os.Stderr
	fmt.Fprintln(os.Stderr, "Starting a private desktop...")
	if os.Geteuid() == 0 {
		fmt.Fprintln(os.Stderr, "Warning: this desktop runs as root. Prefer an unprivileged user.")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// The session only detaches after startup and closes this pipe when ready.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	finished := make(chan struct{})
	go func() {
		select {
		case <-signals:
			cmd.Process.Signal(syscall.SIGTERM)
		case <-finished:
		}
	}()
	_, err = io.Copy(os.Stdout, out)
	signal.Stop(signals)
	close(finished)
	if err != nil {
		return err
	}
	if !control(root, "ping", io.Discard) {
		return errors.New("startup failed")
	}
	return cmd.Process.Release()
}

func control(root, action string, out io.Writer) bool {
	conn, err := net.DialTimeout("unix", filepath.Join(root, "control.sock"), time.Second)
	if err != nil {
		return false
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprintln(conn, action)
	_, err = io.Copy(out, conn)
	return err == nil
}

func lock(root string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(root, "session.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("another session is active or starting")
	}
	return f, nil
}

func remove(root, home string) error {
	f, err := lock(root)
	if err != nil {
		return err
	}
	defer f.Close()
	self, _ := os.Executable()
	installed := filepath.Join(home, ".local/bin/desk")
	if self == installed {
		if err := os.Remove(installed); err != nil {
			return err
		}
	}
	for _, p := range []string{"selkies-" + selVersion, "cloudflared-" + cfVersion, "session.lock", "control.sock"} {
		if err := os.RemoveAll(filepath.Join(root, p)); err != nil {
			return err
		}
	}
	os.Remove(root) // Leave any unrelated files alone.
	fmt.Println("Desk removed.")
	return nil
}

func socketClient(path string) *http.Transport {
	return &http.Transport{DialContext: unixDial(path)}
}
