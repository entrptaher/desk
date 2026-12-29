package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"
)

// https://localhost.run/docs/security
const runHostKey = "localhost.run ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAILVqOuSMnyeGDVO1lG6EaG5In/dXABCchhmHKkuRU2s9\n"

var runHost = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.app\.lhr\.life$`)

func (p tunnelProbe) localhostRun(ctx context.Context, addr, dir string) (*process, string, error) {
	hosts := filepath.Join(dir, "known_hosts")
	if err := os.WriteFile(hosts, []byte(runHostKey), 0600); err != nil {
		return nil, "", err
	}
	cmd := exec.Command("ssh", "-F", "/dev/null", "-T",
		"-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes",
		"-o", "HostKeyAlgorithms=ssh-ed25519", "-o", "UserKnownHostsFile="+hosts, "-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "IdentityFile=none", "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none",
		"-o", "ExitOnForwardFailure=yes", "-o", "ServerAliveInterval=30",
		"-R", "80:"+addr, "nokey@localhost.run", "--", "--output", "json")
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "PATH=" + os.Getenv("PATH")}
	cmd.Stderr = io.Discard
	reader, writer := io.Pipe()
	proc, err := launch(cmd, writer)
	if err != nil {
		reader.Close()
		writer.Close()
		return nil, "", fmt.Errorf("start localhost.run SSH client: %w", err)
	}
	go func() { <-proc.done; writer.Close() }()
	registered := make(chan string, 1)
	go func() {
		defer reader.Close()
		defer close(registered)
		var host string
		sc := bufio.NewScanner(reader)
		for sc.Scan() {
			var event struct {
				Type string `json:"type"`
				Data struct {
					Address string `json:"address"`
				} `json:"data"`
			}
			if json.Unmarshal(sc.Bytes(), &event) != nil || event.Type != "run.localhost.tunnel.registered" {
				continue
			}
			next := event.Data.Address
			if !runHost.MatchString(next) || (host != "" && host != next) {
				// A rotated origin no longer matches the session's security checks.
				reader.Close()
				proc.stop()
				return
			}
			if host == "" {
				host = next
				registered <- "https://" + host
			}
		}
	}()
	timer := time.NewTimer(45 * time.Second)
	defer timer.Stop()
	select {
	case origin := <-registered:
		if origin == "" {
			err = errors.New("localhost.run registration failed. Check SSH access and the pinned host key")
		} else {
			err = p.wait(ctx, origin, proc.done, false, 2*time.Second)
			if err == nil {
				return proc, origin, nil
			}
		}
	case <-timer.C:
		err = errors.New("localhost.run registration timed out. Check outbound SSH")
	case <-ctx.Done():
		err = ctx.Err()
	}
	proc.stop()
	return nil, "", err
}
