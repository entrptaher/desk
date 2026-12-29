# Desk

Open a Linux desktop in your browser. Run this on the remote machine as the user whose desktop you want.

```sh
curl -fsSL https://raw.githubusercontent.com/entrptaher/desk/main/install.sh | sh
```

Open the printed link. **Anyone with the full link can control the desktop.** Run `~/.local/bin/desk stop` to revoke it.

[![Run one command on Linux, open the private link, and browse files in the remote desktop](assets/demo.svg)](assets/demo.svg)

```mermaid
flowchart LR
    B[Browser] <-->|HTTPS| T[Cloudflare Quick Tunnel]
    T <-->|Login, signaling and fallback| D[Desk]
    D <-->|Private socket| S[Selkies]
    B <-->|Direct WebRTC| S
```

Desk uses your X11 or Wayland session when available. On a headless host it starts a virtual desktop with your installed apps. Use `--headless` to request a separate desktop. If WebRTC stalls for 12 seconds, Desk tries WebSockets through the same link.

- **Requirements** · Linux x86-64 or ARM64 with glibc, curl and outbound tunnel access. No client app or account.
- **Controls** · Run `~/.local/bin/desk` again for the link. Add `status`, `stop` or `remove` to manage it.
- **Local only** · Start with `~/.local/bin/desk --local` for loopback port 8844 without a tunnel.

Built on [Selkies](https://github.com/selkies-project/selkies) and [Cloudflare Quick Tunnels](https://developers.cloudflare.com/tunnel/get-started/quick-tunnels/). Intended for temporary sessions.
