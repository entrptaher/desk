# Desk Rust engine

Share an existing Linux X11 desktop with one browser. This standalone engine uses Rust, libyuv and x264. It runs independently of Selkies.

## Build on Debian 13

Install a current stable Rust toolchain with Cargo. From the repository root, run

```sh
cd engine
sudo apt-get install build-essential libx264-dev libyuv-dev
cargo build --locked --release
```

For a separate Debian 13 host of the same architecture, copy `target/release/desk-rs` and install `libx264-164` and `libyuv0`. The executable embeds the viewer.

## Connect

**Keep the full link private. Anyone with it can control the desktop.** Stop the process with Ctrl+C to revoke the link.

Run as the desktop user, with that session's `DISPLAY` and `XAUTHORITY`. From a terminal in the desktop, run

```sh
./target/release/desk-rs --port 8844
```

Open the printed URL on that machine. Omit `--port` to select a free loopback port. The defaults are `--fps 60` and `--bitrate 12000` (kbps).

For a remote desktop, start the same command on the host. On your computer, forward the same port and keep SSH open.

```sh
ssh -N -o ExitOnForwardFailure=yes -L 127.0.0.1:8844:127.0.0.1:8844 user@host
```

Open the original `http://127.0.0.1:8844/#…` link locally. This needs no reverse proxy. The viewer first attempts direct WebRTC. To keep video and input inside the SSH forward, insert `?mode=ws` before the fragment, as in `http://127.0.0.1:8844/?mode=ws#…`.

For an existing HTTPS reverse proxy, use `--port 8844 --origin https://desk.example.com`. Replace the example with your exact public origin. Forward `/` and WebSocket upgrades at `/ws` to `127.0.0.1:8844`. Preserve the public `Host` and the browser's `Origin`. Desk still listens only on loopback.

## Requirements

The viewer attempts WebSocket fallback if WebRTC fails or video does not arrive within 12 seconds. WebSocket video requires WebCodecs with H.264 support on HTTPS or loopback. Use the original link to reconnect.

Use an X server with XTEST and 24-bit little-endian TrueColor in 32-bit pixels. Each dimension must be even and between 16 and 4096 pixels. Total area cannot exceed 4096 × 2160 pixels. Reconnect after a resolution change. MIT-SHM and XDamage are optional.

## Design and licensing

Desk uses absolute frame deadlines and briefly re-encodes the last converted picture when XDamage reports no changes. These ideas come from [Airhand’s architecture notes](https://github.com/sqlpxc/airhand/blob/main/docs/architecture.md) ([MIT license](https://github.com/sqlpxc/airhand/blob/main/LICENSE)). Desk implements them independently. No Airhand source was copied. The linked [libx264](https://www.videolan.org/developers/x264.html) has separate licensing terms.

WebRTC keeps only the latest pending hover on an optional unordered channel without retransmissions. When both ends negotiate `packedHover`, the viewer sends a 12-byte binary payload per hover. It uses JSON otherwise or when the sequence number exceeds 32 bits. Clicks, drags, scrolls, keys and releases use reliable, ordered input. WebSocket keeps all input ordered.

With XDamage, Desk can capture up to six changed frames early within 96 ms of a key, button or wheel event. Each capture can start at most 1.5 frame periods before its scheduled deadline.

Desk timestamps RTP at capture and requests zero playout delay when the browser negotiates that extension. The adaptive WebSocket window uses transport pongs. A proxy can reply before the viewer sees a frame. Desk independently implements the queue-control idea from [MIT-licensed BloodDesk 3.4.5](https://github.com/Dafenxz0/blooddesk/blob/v3.4.5/src/net.blood#L3060-L3100). No BloodDesk code was copied.

## Diagnostics

Set `DESK_STATS=1` on the host for diagnostics. Add `?stats=1` before the link fragment to inspect `window.__deskStats` in the browser. Available fields depend on the browser and transport. These timings do not measure end-to-end input delay.

The session trace excludes key values, pointer coordinates and frame contents.

1. Run `DESK_TRACE=1 ./target/release/desk-rs --port 8844` on the host. Read the `desk_trace` lines on stderr.
2. Open the link with `?stats=1` before `#` (or `?mode=ws&stats=1` for WebSocket).
3. Inspect `window.__deskTrace.inputs` and `window.__deskTrace.frames` in the browser console before disconnecting.
4. Match browser and host inputs by `seq`. Match host `frame` and `send` records by `capture_us`.
5. Match sends to browser frames by `rtp` when available on WebRTC, or by `ordinal` on WebSocket.

Host timestamps use microseconds. Browser timestamps use milliseconds on a separate clock. Calculate intervals only within one clock. Use an external screen recording to verify which frame first shows the response.
