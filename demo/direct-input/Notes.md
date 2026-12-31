# Desk input and presentation measurements

The test used the same two temporary 2-vCPU, 4 GiB Instabox machines for every client. One ran a 1920 × 1080 Linux desktop with Thunar and Papirus. The other ran Chromium at 100% scale on a matching display. The private WireGuard route used a direct connection. The initial eight pings averaged 109.3 ms. No delay or loss was added. The WebRTC browser reported a private UDP candidate, and the traffic counters confirmed that the video passed through the private interface. The Mac coordinated the sessions.

## Builds and order

The pushed control used the exact fa86e544bed76ab03cee4cf2ccc1f9ab66b262e0 source. Selkies 2.3.2 used the existing Go launcher with its balanced preset. Each Rust build used 60 FPS and a 12 Mbps target. The comparison used one active viewer at a time.

- rA, cA and fA are the first pass of Selkies, the pushed Rust build and the initial revision.
- fB, cB and rB are the reverse pass. The initial revision had an incomplete file sequence and an extra trial. Read incident.md before comparing results.
- fTraceC and fD are additional runs of the revised build on the same machines. This follow-up ran last. Its results include any differences in machine load or network conditions during that period. The experiments measure the builds as a whole. They do not isolate the effects of each code change.

All new Rust builds separate replaceable hover messages from ordered input. A sequence number and a reference to the last reliable message prevent delayed hover updates from undoing later clicks or drags. When the optional channel is unavailable, the viewer can still use ordered delivery. Only real dirty frames receive priority. Repeated frames can wait briefly for a repaint, and the sender never discards reference frames after encoding. The initial revision advances up to two paints within 32 ms. The revised build extends priority to a bounded burst of up to six paints during the first 96 ms. It also negotiates compact pointer messages. The compiler and source hashes identify the builds in the archive.

## Workloads

Each session includes 40 keypresses in an animated X11 application, three complete twelve-action file sequences, a motion-only test, and 40 keypresses with concurrent pointer movement. The animated application draws a visual counter and frame ID along with their inverted bits. The viewer reads them from its screen. The host independently records the counter and source frame. Every scored response must match the displayed source ID. For file actions the clock starts when the viewer sends the event with XTest. We sample a grid in the visible file pane. The timer stops at the first of two consecutive samples in which at least half the changing pixels match their final colors. Cursor regions are masked. The test uses the viewer clock throughout. It excludes physical keyboard and monitor delays.

Results.csv pools each client's two complete passes. Each maximum is the single slowest observed response. P95 uses nearest rank. The combined latency includes 72 file actions, 80 keypresses under motion, and 80 with simultaneous pointer movement per client. Do not interpret this mix as a population estimate. Sampling intervals, the desktop application, the viewer and the network can all affect the result.

Motion FPS counts distinct visible frame IDs in the central eight seconds of the ten-second test. Heavy FPS counts distinct source IDs visible during the central fourteen seconds of the keypress test. The FPS and memory columns average both sessions. Host memory is median sampled RSS during motion, including the Selkies launcher but excluding the X server, workload, viewer and tunnel. Motion MB counts received video payload across the ten-second scene and its transitions. Input channel byte counts cover application messages only and exclude protocol overhead. Static icon error measures absolute per-channel RGB differences on a 0 to 255 scale.

## Traces

The first session for each new build used DESK_TRACE=1 and ?stats=1. The second disabled host tracing. This separates the normal configuration from the extra diagnostic work. The session trace contains timing and sequence fields. The synthetic input driver log separately lists its test actions.

Trace tables link browser and server events by sequence, frame capture and send by capture timestamp, and WebRTC sends to browser presentations by RTP timestamp. WebSocket uses the binary message ordinal. Browser presentation callbacks can skip frames. A missing callback alone does not prove a dropped frame. Host and viewer clocks have independent origins. Each duration uses a single clock. First damage is the next observed XDamage notification after the input flush and can be unrelated. The largest frame during the next 90 ms is a diagnostic proxy for a substantial repaint. The visible-pixel timer remains the score.

## Reproduction

Extract the archive and run the commands below in that folder. Use Python with NumPy and OpenCV. These commands use no sandbox or network connection.

```sh
shasum -a 256 -c SHA256SUMS
bash replay.sh
```

Delta arrays can be decoded by cumulative addition of uint8 values along the time dimension. verify-data.py checks hashes of the restored sample arrays and recomputes each completed file-action time. The other tests retain the numbered host and viewer traces. The four lossless 1080p desktop clips are unscored illustrations. The original three came from the reverse pass. The fFinal clip uses the revised build. Their times are excluded from the benchmark.

## Results and limits

The revised build had the lowest observed maximum of the three main options (Selkies, the pushed control and the revision) in each workload. The largest delay in the combined sample was 185.45 ms, compared with 265.97 ms for Selkies. Median times were 151.77 and 151.70 ms. P95 was 168.04 and 170.74 ms. The small differences in file and mixed-input maxima can be affected by sampling intervals. The larger difference during animation includes a spike in the first Selkies session. Browser statistics reported packet loss in the Selkies sessions. These observations cannot establish a universal worst case or guarantee an advantage on every route.

The largest frame during each traced Backspace burst waited 6.98, 10.50 and 10.32 ms from observed damage to capture in the initial revision. The follow-up reduced those waits to 0.01, 4.55 and 5.28 ms. The revised trace matched all 270 non-move events to input flushes. Browser callbacks matched 3,146 host frame timestamps. During simultaneous motion and typing, the revised client sent 1,021 and 1,019 hover messages. Each had 12 bytes of data. Separate reliable messages carried clicks, keyboard input and pointer positions before key transitions.

Desk used 69.88 MiB during motion, compared with 142.36 MiB for Selkies. The 60 Hz motion sample delivered 56.63 distinct FPS for Desk and 59.75 for Selkies. In those sessions the source itself produced 57.13 and 60 frames per second respectively. The experiment cannot separate the effects of host CPU use, scheduling or time of day. The revised static icon error was 1.159 versus 0.760 for Selkies on a scale of 0 to 255. The revised build received 5.69 MB per motion scene versus 7.43 MB for Selkies. This is a per-scene comparison with unequal frame counts.

Desk-extended-linux-amd64.tar.gz contains the final revision with the source used to build it. Desk-linux-amd64.tar.gz is the initial experimental revision. Both require Linux x86-64, libx264.so.164 and libyuv.so.0. The GitHub branch at fa86e54 is the control. Local source changes after that push are included in the final revision archive.
