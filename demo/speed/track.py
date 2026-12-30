#!/usr/bin/env python3
"""Track the pointer and the window in one take, frame by frame.

Usage: track.py TAKE.mp4 MARKS OUT.json

The take is the client screen at 60 fps. The side-by-side cut uses the panel
region x 480..1440, y 60..960, so only that region is read. Times inside the
recording are mark - rec + 1.0, because the recorder starts one second before
the rec mark.
"""
import json
import subprocess
import sys

import numpy as np

take, marks_path, out_path = sys.argv[1:4]
FPS = 60
PANEL_X, PANEL_Y, PANEL_W, PANEL_H = 480, 60, 960, 900
HANDLE = (615, 189)          # screen coordinates of the grab point on the title bar
MIN_RUN = 100                # a window edge is a row or column this full of window

marks = {}
for line in open(marks_path):
    name, _, ts = line.partition("\t")
    marks[name.strip()] = float(ts)


def video_time(name):
    return marks[name] - marks["rec"] + 1.0


t0 = video_time("drag-ready") - 0.5
t1 = video_time("drag-end") + 0.5
first = int(round(t0 * FPS))
count = int(round((t1 - t0) * FPS))

raw = subprocess.run([
    "ffmpeg", "-loglevel", "error", "-ss", f"{first / FPS:.6f}", "-i", take,
    "-frames:v", str(count),
    "-vf", f"crop={PANEL_W}:{PANEL_H}:{PANEL_X}:{PANEL_Y}",
    "-f", "rawvideo", "-pix_fmt", "rgb24", "-",
], capture_output=True, check=True).stdout

frames = np.frombuffer(raw, dtype=np.uint8).reshape(-1, PANEL_H, PANEL_W, 3)
background = frames[0][5, 5].astype(np.int16)
hx, hy = HANDLE[0] - PANEL_X, HANDLE[1] - PANEL_Y
patch0 = frames[0][hy - 20:hy + 20, hx - 20:hx + 20].astype(np.int16)

rows = []
for index, frame in enumerate(frames):
    mask = np.abs(frame.astype(np.int16) - background).sum(axis=2) > 24
    columns = np.flatnonzero(mask.sum(axis=0) >= MIN_RUN)
    lines = np.flatnonzero(mask.sum(axis=1) >= MIN_RUN)
    patch = frame[hy - 20:hy + 20, hx - 20:hx + 20].astype(np.int16)
    rows.append({
        "frame": first + index,
        "t": round((first + index) / FPS, 4),
        "left": int(columns[0]) + PANEL_X if columns.size else None,
        "right": int(columns[-1]) + PANEL_X if columns.size else None,
        "top": int(lines[0]) + PANEL_Y if lines.size else None,
        "handle_change": int(np.abs(patch - patch0).sum()),
    })

json.dump({
    "take": take,
    "first_frame": first,
    "frames": count,
    "marks": {name: round(video_time(name), 4) for name in
              ("drag-ready", "drag-start", "drag-end")},
    "rows": rows,
}, open(out_path, "w"))
print(f"{take}: {len(rows)} frames from {first} ({t0:.2f}s) to {first + count} ({t1:.2f}s)")
