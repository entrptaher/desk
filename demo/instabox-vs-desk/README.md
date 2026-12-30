# Instabox and Desk on the same desktop

[Watch the 20-second comparison](./Desk-vs-Instabox.mp4?raw=1) · [Full-size frame](./Compare.png) · [All 12 measurements](./Timing.csv)

The first frame shows what each browser displayed 150 ms after Ctrl+A. Look for the blue selection. The Instabox dashboard viewer took 382 ms to show that selection and Desk took 47 ms.

![Instabox and Desk 150 milliseconds after selecting all files in Thunar](./Compare.png)

Across the twelve actions, the median was **394 ms for Instabox** and **44 ms for Desk**. This describes one session with both viewers connected. In an earlier trial with the VNC viewer closed, even direct input on the Linux host showed slow redraws. The slowdown disappeared when the VNC viewer connected. Its cause remains unverified. These results cannot predict standalone performance.

## How the comparison works

The left side is the official Instabox dashboard viewer in control mode, using VNC. The right side is Desk over WebRTC via an Instabox HTTPS link. Both viewed the same TigerVNC display and Thunar window. A second machine ran both Chromium sessions at 1920 × 1080 and 100% zoom.

The [input script](./sources/perform.py) ran in two consecutive passes, Instabox first. Both viewers stayed connected. After alignment on the first click, input schedules differed by at most 1 ms. No network delay was added.

The film starts with a 2.5-second freeze, plays 13.5 seconds continuously at normal speed, then shows the medians for four seconds. Each panel is a 960 × 780 native-resolution crop. The capture rate of 60 fps sets the timing precision to about 17 ms per frame.

The timer starts at the browser's keydown or mousedown timestamp. The input log and X11 recorder use the same client clock. For each action, the analysis compares the file grid before the event with its settled state about 630 ms later. It excludes the cursor areas and pixels that barely changed. The timer stops at the first of two consecutive frames where at least half of the changed pixels are close to their final color.

This measures visible software response, including application redraw. It excludes the physical switch and monitor. The CSV reports rounded milliseconds and zero-based source frame numbers. The median calculation uses the frame times before rounding.

## Check or rebuild

Use the [source recordings](./sources/) and their companion data on macOS with Python 3, NumPy, OpenCV, Pillow, FFmpeg with libx264, and Helvetica Neue. From this directory, run the following commands in a scratch directory so the original files stay intact.

```sh
work=$(mktemp -d)
cp -R sources/. "$work/"
cd "$work"
shasum -a 256 -c pair.sha256
python3 readframes.py instabox2 desk3
python3 assemble.py
python3 verify.py
```

The first command after the checksum step measures the responses. It also calculates the 10% and 90% thresholds for comparison. The final script checks input alignment, samples all 810 real-time frames in each panel against the source, and writes Timing.csv. Run the analysis on an isolated recording only. The input driver sends real clicks and keys to the selected X11 display.

The JSON files contain browser geometry and input times. The trace files contain the input driver's timestamps. The log excerpts contain the capture start and frame count. No active link or viewer profile is needed to reproduce the edit.

## Capture details

The [event logger](./sources/observe.js) reads the local DevTools port of an isolated Chromium profile. It expects the profile name `instabox` for the dashboard viewer and `desk` for the Desk tab. The [input driver](./sources/perform.py) expects the file manager at the same coordinates as the reference recordings. It uses X11 and XTest. The two viewers ran on separate X displays on the same client machine.

The screen recorder captured the center 960 × 900 pixels at offset (480, 80). The edit kept rows 76 through 855 of each recording. The logs retain the X11 capture start time and final frame count. The files named `instabox2` and `desk3` are the matched passes. Their suffixes are take numbers.

The earlier [added-delay demonstration](../speed/README.md) tests a different question. It compares two Desk sessions under different network conditions.
