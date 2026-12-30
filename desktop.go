package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

func ownSocket(path string) bool {
	fi, e := os.Stat(path)
	return e == nil && fi.Mode()&os.ModeSocket != 0 && fi.Sys().(*syscall.Stat_t).Uid == uint32(os.Getuid())
}

func desktop(bin, sock, origin string, opts launchOptions) (string, *exec.Cmd) {
	runtime := os.Getenv("XDG_RUNTIME_DIR")
	if runtime == "" {
		runtime = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	mode := "virtual desktop"
	args := []string{"session", "--desktop", "true"}
	display := ""
	if !opts.headless {
		for _, wl := range []string{os.Getenv("WAYLAND_DISPLAY"), "wayland-1", "wayland-0"} {
			if wl != "" && ownSocket(filepath.Join(runtime, wl)) {
				mode = "Wayland"
				args = []string{"--wayland", "true", "--wayland-host-display", wl, "--mac-cmd-as-ctrl", "false"}
				break
			}
		}
		if mode != "Wayland" {
			for _, x := range []string{os.Getenv("DISPLAY"), ":1", ":0"} {
				match := regexp.MustCompile(`^:([0-9]+)(\.[0-9]+)?$`).FindStringSubmatch(x)
				if len(match) == 0 {
					continue
				}
				s := "/tmp/.X11-unix/X" + match[1]
				if ownSocket(s) || (x == os.Getenv("DISPLAY") && isSocket(s)) {
					mode = "X11"
					display = x
					args = nil
					break
				}
			}
		}
	}
	// The engine probes NVENC/VA-API and falls back to software H.264.
	switch opts.gpu {
	case "auto":
		args = append(args, "--auto-gpu", "true")
	case "off":
		args = append(args, "--auto-gpu", "false", "--use-cpu", "true")
	default:
		args = append(args, "--gpu-id", opts.gpu)
	}
	rate, paint := "cbr", "14,5-50"
	switch opts.quality {
	case "fast":
		// Avoid periodic keyframes and CBR cleanup bursts on sparse desktop changes.
		rate = "crf"
		args = append(args, "--video-crf", "18,5-50")
	case "text":
		rate, paint = "crf", "8,5-50"
		args = append(args, "--video-crf", "16,5-50")
	}
	framerate := fmt.Sprintf("%d,15-%d", opts.fps, opts.fps)
	if opts.fps == 15 {
		framerate = "15-15"
	}
	args = append(args,
		"--unix-socket", sock, "--allowed-origins", origin,
		"--mode", "webrtc", "--enable-dual-mode", "true", "--encoder", "h264enc",
		"--ui-layout", "wish,default,edge", // Toolbar first, with the other layouts available.
		// H.264 8-bit 4:2:0 lets the browser use its hardware decoder when available.
		"--video-10bit", "false", "--video-fullcolor", "false", "--video-streaming-mode", "false",
		"--framerate", framerate, "--video-bitrate", "12000,500-50000",
		"--rate-control-mode", rate, "--congestion-control", "true", "--webrtc-pacer", "true",
		"--video-paintover-crf", paint, "--video-lossless-still", fmt.Sprint(opts.quality != "fast"),
		"--audio-enabled", "false", "--microphone-enabled", "false", "--webcam-enabled", "false",
		"--gamepad-enabled", "false", "--enable-sharing", "false", "--command-enabled", "false",
		"--printing-enabled", "false", "--file-dialogs", "false", "--file-transfers", "none",
		"--enable-basic-auth", "false", "--keyboard-keys-only", "true", "--ui-title", "Desk")
	cmd := exec.Command(bin, args...)
	cmd.Dir, _ = os.UserHomeDir()
	// In particular, ignore inherited Selkies options and tunnel credentials.
	for _, env := range os.Environ() {
		key, _, _ := strings.Cut(env, "=")
		switch key {
		case "HOME", "USER", "LOGNAME", "SHELL", "LANG", "LC_ALL", "TZ", "LD_LIBRARY_PATH", "XAUTHORITY":
			cmd.Env = append(cmd.Env, env)
		}
	}
	cmd.Env = append(cmd.Env, "PATH="+filepath.Dir(bin)+":"+os.Getenv("PATH"))
	if mode == "X11" {
		cmd.Env = append(cmd.Env, "DISPLAY="+display)
	}
	if mode == "Wayland" {
		cmd.Env = append(cmd.Env, "WAYLAND_DISPLAY="+args[3], "XDG_RUNTIME_DIR="+runtime,
			"DBUS_SESSION_BUS_ADDRESS=unix:path="+filepath.Join(runtime, "bus"))
	}
	return mode, cmd
}
func isSocket(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode()&os.ModeSocket != 0
}
