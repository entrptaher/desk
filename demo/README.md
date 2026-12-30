# Desk at native 1080p

[Instabox vs Desk](./instabox-vs-desk/README.md) · [The same drag with added delay](./speed/README.md)

[Watch or download the 30-second demo](./Desk-1080p.mp4?raw=1) · [Inspect a frame](./code.png) · [Run this build](../tools/README.md)

Two T3OS sandboxes connected over direct WebRTC (UDP). The host ran [Orbit](./orbit.py). Chrome on the second machine received the desktop. IPinfo and ipwho.is both placed the host’s network exit in New York, US, and the viewer’s in Strasbourg, France. These are approximate IP locations, not verified data center addresses.

The motion sequence averaged **43.6 FPS** with a **90 ms median round trip**. This was one run. The displayed rate changes as the desktop moves.

## How to read the numbers

- **Video** shows the viewer’s frame rate. [The sampler](./measure.js) measures the change in Chrome’s total video frames minus dropped frames and divides by elapsed time. It samples about once per second. A frame can repeat the same image.
- **Round trip** shows the latest `currentRoundTripTime` for the selected WebRTC ICE candidate pair in milliseconds. It measures the network path. The delay from input to a visible result also depends on capture, encoding, decoding and display time.
- **Recording** is a 60 FPS MP4. Its frame rate is independent of the browser measurement. Both X11 displays and the decoded video were 1920 × 1080. Chrome reported a device pixel ratio and zoom of 1 [before](./pre.json) and [after](./post.json) capture.

The intro replays two seconds of motion, then shows the launcher output with the link masked and the login wait shortened. The continuous 21-second take starts at 00:09. The lower strip uses the latest completed sample at each frame. The motion average covers all 16 full sample intervals starting at least four seconds into the take and ending before it finishes. The viewer presented 698 frames in 15.9992 seconds and dropped four.

## Inspect or repeat the measurement

[The sample log](./telemetry.json) includes the capture start, browser timestamps, interval counts and frame numbers. The field `t` is the sample time relative to the start of the continuous take. The field `first` is the first recording frame at or after the sample, numbered from zero. Samples outside the take give context for its start and end.

Install Python 3, NumPy and pygame on the host. Run `python3 orbit.py` through Desk. Drag and release the pointer. Escape closes the app.

For a new measurement, use a separate Chrome profile with a loopback-only debugging port. Keep that port private. With one visible Desk tab connected through WebRTC, run Node.js 22 or newer on the viewer. Replace 9222 with the local debugging port.

```sh
CDP_PORT=9222 node measure.js 25 > samples.jsonl
```

Restart the sampler after reconnecting. The test session and both sandboxes have been removed.
