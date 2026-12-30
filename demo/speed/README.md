# Desk: connect, load, slow and fast

[Watch or download the 18-second video](./desk-speed.mp4?raw=1)

Three parts, recorded from two sandboxes in Strasbourg, France, connected over
direct WebRTC (UDP). The video is 1920 × 1080 at 60 fps and nothing in it is
scaled.

1. **Start it.** `./desk-instabox my-box` prints the link. The host name and the
   token are printed as dots, because anyone with the link can control the
   desktop.
2. **Open the link.** The desktop appears 12.3 s later. This part runs at 3×
   speed and says so on screen.
3. **The same drag, side by side.** Left: 300 ms added to the link. Right:
   nothing added. Both panels are the same 960 × 900 region of the two
   recordings, aligned on the frame where the window is grabbed.

What the panels measured over the drag: **36 fps and a 301 ms round trip** with
the delay, **36 fps and a 1 ms round trip** without it. The frame rate is the
same on both sides, because the delay holds packets instead of dropping them.
What changes is how long the window takes to follow the pointer: **0.33 s** with
the delay and **0.03 s** without it, counted from the frames. The frame rate is
the number of frames the browser presented and the round trip is the selected ICE
candidate pair's `currentRoundTripTime`. Both come from one run.

The delay is real, not a slow-down of the recording. The sandbox kernel has no
`netem`, so `delay-up.sh` marks every UDP packet the client box sends, routes it
into a tun device, and `delay-tun.py` holds it there for 300 ms before it leaves
on `eth0`. Return traffic is untouched, so the round trip grows by 300 ms and
the picture stays as sharp and as smooth as it was.

## Privacy

Anyone with the link can control the desktop, so the link is never on screen:
the terminal prints the host name and the token as dots, and Chromium runs in
kiosk mode, so there is no address bar. Nothing in the video is blurred or
masked, because nothing has to be. The link was revoked and its port unpublished
after the recording.

## Repeat it

Use disposable machines only. These scripts close applications, replace browser profiles, and change network settings. The launch scene replays a command for illustration. The recorded host started Desk with `DISPLAY=:9` and an explicit public URL. The standard launcher does not set that variable. For an existing published port, pass the same display and origin to Desk directly. The FPS labels are rounded medians of nonzero samples from these takes. Recalculate them before using new footage.

Host box: a plain background, Papirus icons at 48 px, Inter text and one file
manager window to drag.

```sh
instabox push my-box demo/speed/box/host-desktop.sh /data/home/host-desktop.sh
instabox exec my-box -- /data/home/host-desktop.sh :9
# Use a dedicated box with this branch installed and port 41812 free.
url=$(instabox port publish my-box 41812 --public --name Desk --json | jq -er .url)
instabox exec my-box -- "DISPLAY=:9 ~/.local/bin/desk --public-url '$url' --port 41812"
instabox push my-box demo/speed/box/place-window.sh /data/home/place-window.sh
instabox exec my-box -- /data/home/place-window.sh 525 174
```

Client box (`agent-browser` template, Xvfb `:0` at 1920 × 1080, Chromium in
kiosk mode with a loopback-only debugging port on 9222):

```sh
instabox push desk-client demo/speed/box/. /data/home
instabox push desk-client demo/capture/cdp.mjs /data/home/demo/capture/cdp.mjs
# save the launcher output, link included, as /data/home/launch.json: a JSON
# list of [time, text] pairs, the format replay.py reads
instabox exec desk-client -- /data/home/take.sh fast
instabox exec desk-client -- /data/home/delay-up.sh 300
instabox exec desk-client -- /data/home/take.sh slow
instabox exec desk-client -- /data/home/delay-down.sh
instabox exec my-box -- '~/.local/bin/desk stop'
instabox port unpublish my-box 41812
```

Pull the two takes back and cut the video:

```sh
python3 analyze.py takes/marks-fast takes/samples-fast.jsonl drag-start drag-end
python3 track.py takes/take-fast.mp4 takes/marks-fast takes/track-fast.json
python3 track.py takes/take-slow.mp4 takes/marks-slow takes/track-slow.json
python3 compose.py takes/take-fast.mp4 takes/take-slow.mp4 takes/marks-fast \
  takes/track-fast.json takes/track-slow.json desk-speed.mp4
```

`take.sh` drives the browser with real X input through `xdotool`, so the
recording shows a pointer moving the way a person's would, and it runs the same
pointer path with the same timing in both takes. `track.py` finds the frame
where the window is grabbed and the frame where it starts to move, which is
where the two panels are aligned and where the follow time on screen comes from.
`compose.py` draws the caption bar with Helvetica Neue, so it runs on macOS.
