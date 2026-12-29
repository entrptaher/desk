package main

import (
	"net"
	"path/filepath"
	"slices"
	"testing"
)

func TestDesktopDefaults(t *testing.T) {
	check := func(headless bool) string {
		t.Helper()
		mode, cmd := desktop("/test/bin/selkies", "/private/desk.sock", "https://example.test", headless)
		for flag, want := range map[string]string{
			"--ui-layout": "wish,default,edge",
			"--encoder":   "h264enc", "--video-10bit": "false", "--video-fullcolor": "false",
			"--framerate": "60,15-60", "--video-streaming-mode": "false",
			"--rate-control-mode": "cbr", "--congestion-control": "true", "--video-bitrate": "12000,500-50000",
			"--video-paintover-crf": "14,5-50", "--video-lossless-still": "true",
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
