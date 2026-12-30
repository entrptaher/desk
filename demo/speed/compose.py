#!/usr/bin/env python3
"""Compose the side-by-side speed video from the two takes.

Usage: compose.py FAST.mp4 SLOW.mp4 MARKS-FAST TRACK-FAST.json TRACK-SLOW.json OUT.mp4

Part A is the fast take: the launcher printing the link, then the link loading.
Part B is the same window drag in both takes, side by side, aligned on the
frame where the window is grabbed. Nothing is scaled: the panels are two
960x900 crops of the 1920x1080 recordings, and the bar is drawn below them.
"""
import json
import os
import subprocess
import sys
import tempfile

from PIL import Image, ImageDraw, ImageFont

fast_take, slow_take, marks_path, fast_track, slow_track, out = sys.argv[1:7]

FPS = 60
PANEL_X, PANEL_Y, PANEL_W, PANEL_H = 480, 60, 960, 900
LEAD, LENGTH = 30, 360    # frames of rest before the grab, frames shown per panel
SPEED = 3                 # the load is shown this much faster
BAR_Y, BAR_H = 900, 180
BG, WHITE, GREY, DIM = (17, 20, 26), (242, 244, 247), (196, 203, 214), (139, 148, 163)
FONT = "/System/Library/Fonts/HelveticaNeue.ttc"
TITLE = ImageFont.truetype(FONT, 40, index=1)     # Bold
DETAIL = ImageFont.truetype(FONT, 27, index=0)    # Regular
NOTE = ImageFont.truetype(FONT, 24, index=0)

# Medians over the drag, from analyze.py on the two sample files.
FAST_FPS, FAST_RTT = 35.6, 1
SLOW_FPS, SLOW_RTT = 36.0, 301
DELAY_MS = 300            # what delay-up.sh added to the slow link

marks = {}
for line in open(marks_path):
    name, _, stamp = line.partition("\t")
    marks[name.strip()] = float(stamp)


def video_time(name):
    """The recorder starts one second before the rec mark."""
    return marks[name] - marks["rec"] + 1.0


def grab_and_lag(path):
    """The frame where the window is grabbed, and how long it then takes to move."""
    rows = json.load(open(path))["rows"]
    grab = next(row["frame"] for row in rows if row["handle_change"] > 50000)
    rest = rows[0]["left"]
    move = next(row["frame"] for row in rows if row["left"] != rest)
    return grab, (move - grab) / FPS


fast_grab, fast_lag = grab_and_lag(fast_track)
slow_grab, slow_lag = grab_and_lag(slow_track)
fast_start, slow_start = fast_grab - LEAD, slow_grab - LEAD

a1_start, a1_end = 1.2, video_time("load-start") - 0.06
a2_start, a2_end = video_time("load-start"), video_time("load-ready") + 3.5
load_seconds = marks["load-ready"] - marks["load-start"]


work = tempfile.mkdtemp(prefix="desk-speed-")


def bar(name, lines):
    """lines: (centre x, centre y, font, colour, text) drawn on the bar colour."""
    path = os.path.join(work, name)
    image = Image.new("RGB", (1920, BAR_H), BG)
    draw = ImageDraw.Draw(image)
    for centre_x, centre_y, font, colour, text in lines:
        draw.text((centre_x, centre_y - BAR_Y), text, font=font, fill=colour, anchor="mm")
    image.save(path)
    return path


bar_a1 = bar("bar-a1.png", [
    (960, 960, TITLE, WHITE, "1 · Start it"),
    (960, 1022, DETAIL, GREY,
     "The launcher prints a private link. It is hidden here, because anyone with the link can control the desktop."),
])
bar_a2 = bar("bar-a2.png", [
    (960, 960, TITLE, WHITE, "2 · Open the link"),
    (960, 1022, DETAIL, GREY,
     f"The desktop appears {load_seconds:.1f} s later. This part is shown {SPEED}× faster."),
])
bar_b = bar("bar-b.png", [
    (480, 946, TITLE, WHITE, f"{DELAY_MS} ms added to the link"),
    (480, 998, DETAIL, GREY,
     f"{SLOW_FPS:.0f} fps · {SLOW_RTT:.0f} ms round trip · the window follows {slow_lag:.2f} s later"),
    (1440, 946, TITLE, WHITE, "Nothing added"),
    (1440, 998, DETAIL, GREY,
     f"{FAST_FPS:.0f} fps · {FAST_RTT:.0f} ms round trip · the window follows {fast_lag:.2f} s later"),
    (960, 1048, NOTE, DIM,
     "3 · The same desktop and the same drag on both sides. Both sandboxes are in Strasbourg, France."),
])

crop = f"crop={PANEL_W}:{PANEL_H}:{PANEL_X}:{PANEL_Y}"
# Part A keeps the whole width but the same rows as the panels, which drops the
# toolbar the page keeps at the top of the screen.
frame_a = (f"crop=1920:{PANEL_H}:0:{PANEL_Y},"
           f"pad=1920:1080:0:0:color=0x{BG[0]:02x}{BG[1]:02x}{BG[2]:02x}")
filtergraph = (
    "[0:v]split=3[f1][f2][f3];"
    f"[f1]trim=start={a1_start}:end={a1_end},setpts=PTS-STARTPTS,{frame_a},fps={FPS}[a1v];"
    f"[a1v][2:v]overlay=0:{BAR_Y}:shortest=1[a1];"
    f"[f2]trim=start={a2_start}:end={a2_end},setpts=(PTS-STARTPTS)/{SPEED},"
    f"{frame_a},fps={FPS}[a2v];"
    f"[a2v][3:v]overlay=0:{BAR_Y}:shortest=1[a2];"
    f"[f3]trim=start_frame={fast_start}:end_frame={fast_start + LENGTH},"
    f"setpts=PTS-STARTPTS,{crop}[fast];"
    f"[1:v]trim=start_frame={slow_start}:end_frame={slow_start + LENGTH},"
    f"setpts=PTS-STARTPTS,{crop}[slow];"
    "[slow][fast]hstack=inputs=2,"
    f"pad=1920:1080:0:0:color=0x{BG[0]:02x}{BG[1]:02x}{BG[2]:02x},"
    f"drawbox=x=959:y=0:w=2:h={BAR_Y}:color=0x0b0d11:t=fill,fps={FPS}[panels];"
    f"[panels][4:v]overlay=0:{BAR_Y}:shortest=1[b];"
    "[a1][a2][b]concat=n=3:v=1:a=0,format=yuv420p[v]"
)

print(f"part A1 {a1_start:.2f}-{a1_end:.2f} s, part A2 {a2_start:.2f}-{a2_end:.2f} s "
      f"at {SPEED}x, load {load_seconds:.2f} s")
print(f"part B: fast frames {fast_start}-{fast_start + LENGTH} (grab {fast_grab}, "
      f"lag {fast_lag:.3f} s), slow frames {slow_start}-{slow_start + LENGTH} "
      f"(grab {slow_grab}, lag {slow_lag:.3f} s)")

subprocess.run([
    "ffmpeg", "-y", "-loglevel", "error", "-stats",
    "-i", fast_take, "-i", slow_take,
    "-loop", "1", "-framerate", str(FPS), "-t", "30", "-i", bar_a1,
    "-loop", "1", "-framerate", str(FPS), "-t", "30", "-i", bar_a2,
    "-loop", "1", "-framerate", str(FPS), "-t", "30", "-i", bar_b,
    "-filter_complex", filtergraph, "-map", "[v]",
    "-c:v", "libx264", "-preset", "medium", "-crf", "16", "-r", str(FPS),
    "-pix_fmt", "yuv420p", "-movflags", "+faststart", "-an", out,
], check=True)
print("wrote", out)
