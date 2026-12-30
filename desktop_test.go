package main

import (
	"net"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDesktopDefaults(t *testing.T) {
	check := func(headless bool) string {
		t.Helper()
		mode, cmd := desktop("/test/bin/selkies", "/private/desk.sock", "https://example.test", launchOptions{headless: headless}.withDefaults())
		for flag, want := range map[string]string{
			"--ui-layout": "wish,default,edge",
			"--encoder":   "h264enc", "--video-10bit": "false", "--video-fullcolor": "false",
			"--framerate": "60,15-60", "--video-streaming-mode": "false",
			"--rate-control-mode": "cbr", "--congestion-control": "true", "--video-bitrate": "12000,500-50000",
			"--video-paintover-crf": "14,5-50", "--video-lossless-still": "true",
			"--auto-gpu": "true", "--webrtc-pacer": "true",
		} {
			i := slices.Index(cmd.Args, flag)
			if i < 0 || i+1 >= len(cmd.Args) || cmd.Args[i+1] != want {
				t.Errorf("%s: want %s %s", mode, flag, want)
			}
		}
		return mode
	}
	check(false) // The host display, including X11 when present.
	dir := t.TempDir()
	conn, err := net.ListenPacket("unixgram", filepath.Join(dir, "wl"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("WAYLAND_DISPLAY", "wl")
	if mode := check(false); mode != "Wayland" {
		t.Fatal(mode)
	}
	if mode := check(true); mode != "virtual desktop" {
		t.Fatal(mode)
	}
}

func TestDesktopPresets(t *testing.T) {
	for input, want := range map[string]map[string]string{
		"--quality fast --fps=120 --gpu off": {
			"--framerate": "120,15-120", "--auto-gpu": "false", "--use-cpu": "true",
			"--video-streaming-mode": "false", "--video-lossless-still": "false",
			"--video-crf": "18,5-50", "--rate-control-mode": "crf", "--webrtc-pacer": "true",
			"--encoder": "h264enc", "--video-10bit": "false", "--video-fullcolor": "false",
		},
		"--quality=text --fps 15 --gpu=2": {
			"--framerate": "15-15", "--gpu-id": "2",
			"--video-streaming-mode": "false", "--video-lossless-still": "true",
			"--rate-control-mode": "crf", "--video-crf": "16,5-50", "--video-paintover-crf": "8,5-50",
		},
	} {
		opts, err := parseLaunch(strings.Fields(input))
		if err != nil {
			t.Fatal(err)
		}
		_, cmd := desktop("/test/bin/selkies", "/private/desk.sock", "https://example.test", opts.withDefaults())
		for flag, value := range want {
			i := slices.Index(cmd.Args, flag)
			if i < 0 || i+1 >= len(cmd.Args) || cmd.Args[i+1] != value || slices.Contains(cmd.Args[i+1:], flag) {
				t.Errorf("%q: expected exactly one %s %s", input, flag, value)
			}
		}
	}
}
