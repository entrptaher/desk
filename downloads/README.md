# Desk branch build

[Download the launchers and Linux installer](./Desk-linux.zip?raw=1) · [SHA-256 checksum](./SHA256SUMS) · [Build from source](../tools/README.md) · [Native 1080p demo](../demo/README.md)

The archive includes the Linux x86-64 and ARM64 builds in a single installer. Keep the three files together. The installer is named `Desk-private.sh` because it was built independently of the tagged releases. It contains no account or desktop credentials.

To start a session from your Mac, extract the archive and use the name of a running Instabox sandbox in your active CLI profile.

```sh
unzip Desk-linux.zip -d desk
cd desk
./desk-instabox my-box
```

Keep the printed link private. Anyone with the full link can control the desktop. To unpublish the port and revoke the session, run `./desk-instabox stop my-box` on the same computer.

This build was tested with Instabox HTTPS and WebRTC. Cloudflare Quick Tunnel and localhost.run can depend on DNS availability, shared bandwidth and rate limits. See the [other connection methods](../tools/README.md).
