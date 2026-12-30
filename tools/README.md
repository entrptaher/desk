# Run Desk from this branch

Build and check the launchers from the repository root on macOS or Linux.

```sh
./tools/build.sh
./tools/smoke.sh
cd dist
```

Use Go 1.24+, Bash, gzip, base64 and either sha256sum or shasum. The build makes a Linux installer and two launchers. Keep all three together. The root `install.sh` still downloads the published release.

The target needs x86-64 or ARM64 Linux with glibc, gzip, base64 and sha256sum. The installer puts this build in `~/.local/bin/desk` and starts it. First use downloads Selkies and, for Cloudflare, cloudflared. The installer accepts the same build, the previous private build or v0.1.3 and refuses to replace other executables.

**Keep the entire printed link private.** Anyone with the link can control the desktop. Choose one route and open the link in your browser.

## Video

Start a fresh session to change settings. The defaults are balanced, 60 fps and automatic GPU detection.

```sh
DESK_QUALITY=fast DESK_FPS=60 ./desk-instabox my-box
DESK_QUALITY=text ./desk-mac user@host
```

On Linux use `--quality balanced|fast|text`, `--fps 15..120` and `--gpu auto|off|N`. The helpers also accept `DESK_GPU`. The frame rate is a target. The browser chooses the decoder.

Fast requests minimal buffering on healthy WebRTC connections. Sustained loss can temporarily increase the buffer. Text uses higher still-image quality. On supported local X11 displays it sends exact PNG updates after motion settles. Video stays available if capture fails.

## Instabox

Use a signed-in Instabox CLI and jq locally, and Python 3 in the sandbox. Replace `my-box` with its name.

```sh
./desk-instabox my-box
```

The helper publishes a public HTTPS route and starts Desk with `--public-url`. Add a port after the name to choose one. Run `./desk-instabox stop my-box` from the same account and computer to unpublish the port and stop Desk.

For another provider, first route HTTPS and WebSockets to `127.0.0.1:8844` on Linux. Preserve the public Host header. Substitute your own bare HTTPS origin below.

```sh
ssh user@host 'sh -s -- --public-url https://desk.example.com --port 8844' < Desk-private.sh
```

## Private SSH

```sh
./desk-mac -p 22 user@host
```

This uses `--local` and OpenSSH. Open the 127.0.0.1 link on the computer that ran the command. Set `DESK_PORT` to change port 9191. Ctrl+C closes the forward. The Linux session stays active.

## Cloudflare Quick Tunnel

```sh
ssh user@host 'sh -s' < Desk-private.sh
```

Allow outbound HTTPS and TCP 7844. If Cloudflare cannot register or verify the hostname, try another route.

## localhost.run

```sh
ssh user@host 'sh -s -- --localhost-run' < Desk-private.sh
```

The Linux host needs OpenSSH and outbound SSH access to localhost.run.

## Stop or change routes

For Instabox, use the helper above. Otherwise run `~/.local/bin/desk stop` on Linux to revoke the link before switching routes. Use `~/.local/bin/desk remove` to remove Desk and its downloads.
