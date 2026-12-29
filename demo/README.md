# Desk at native 1080p

[Download the 32-second walkthrough](./Desk-1080p.mp4?raw=1) · [Inspect a source frame](./code.png) · [Run this branch](../tools/README.md)

One T3OS sandbox runs the desktop and [orbit.py](./orbit.py). A second runs Chrome. Desk publishes a temporary Instabox HTTPS link and streams the desktop over WebRTC. The demonstration uses the Instabox launcher and the public URL mode.

The opening replays the launcher output with the hostname and key masked. The edit shortens the wait for login. The 23-second terminal and application segment runs continuously at the recorded speed. The temporary link is revoked.

## Capture settings

Both X11 displays were 1920 × 1080 at 96 DPI. Chrome ran at 100% zoom with a device pixel ratio of 1. The decoded video filled the entire viewport. The browser measurements [before](./pre.json) and [after](./post.json) include the decoded size, bounds, zoom, device pixel ratio, and frame count.

The viewer captured RGB at 30 frames per second. The MP4 uses H.264 with square pixels. All 690 decoded frames of the continuous segment matched the encoded take after assembly. Download the MP4 to inspect it at 100% in a player.

## Try the example

Copy orbit.py to the remote Linux desktop. Install Python 3, NumPy and pygame there. From that desktop, run the following command.

```sh
python3 orbit.py
```

Drag the particles, then release the pointer. Press Escape to quit.
