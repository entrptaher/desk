#!/bin/bash
# One take on the client box: the desktop link loading, then the same window drag
# twice round a rectangle. The pointer path and its timing are fixed here, so the
# fast and the slow take differ only in the delay delay-up.sh added to the link.
# Usage: take.sh <fast|slow> [OUT.mp4]
set -uo pipefail
export DISPLAY=:0
export CDP_PORT=9222
home=/data/home
kind=${1:-fast}
take=${2:-$home/take-$kind.mp4}
marks=$home/marks-$kind
handle=615,189
# two laps of the same rectangle: right 400, down 140, left 400, up 140
drag="drag:$handle;1015,189;1015,329;615,329;$handle;1015,189;1015,329;615,329;$handle"

case $kind in
  slow) hold=2.5 ;;
  *) hold=0.9 ;;
esac

frame() {
  ffmpeg -y -loglevel error -f x11grab -draw_mouse 1 -video_size 1920x1080 -i :0.0 \
    -frames:v 1 "$home/$1"
}
launch() {
  setsid chromium --user-data-dir=/tmp/chrome-prof --force-device-scale-factor=1 \
    --remote-debugging-port=9222 --no-first-run --no-default-browser-check \
    --hide-crash-restore-bubble --disable-features=Translate,MediaRouter \
    --deny-permission-prompts --autoplay-policy=no-user-gesture-required \
    --kiosk "$link" >/tmp/chromium.log 2>&1 </dev/null &
}
mark() { printf '%s\t%s\n' "$1" "$(date +%s.%N)" >> "$marks"; }

pkill -f chromium || true
pkill -f xfce4-terminal || true
sleep 2
rm -rf /tmp/chrome-prof

link=$(python3 - <<'PY'
import json
text = "".join(part for _, part in json.load(open('/data/home/launch.json')))
print(next(line.strip() for line in text.splitlines() if line.startswith('https://')))
PY
)
: > "$marks"

if [ "$kind" = fast ]; then
  # The first run only teaches the profile not to show the sign-in and install
  # buttons; the recording then starts from a cold cache.
  mark warm-start
  launch
  bun "$home/demo/boxact.mjs" 'ready:60000'
  mark warm-ready
  pkill -f chromium || true
  sleep 3
  rm -rf /tmp/chrome-prof/Default/Cache "/tmp/chrome-prof/Default/Code Cache" \
    /tmp/chrome-prof/Default/GPUCache /tmp/chrome-prof/Default/ShaderCache \
    /tmp/chrome-prof/Default/GrShaderCache /tmp/chrome-prof/Default/DawnCache
fi

ffmpeg -y -loglevel error -f x11grab -draw_mouse 1 -framerate 60 -video_size 1920x1080 \
  -i :0.0 -c:v libx264 -preset ultrafast -crf 14 -pix_fmt yuv420p "$take" \
  >/tmp/ffmpeg.log 2>&1 </dev/null &
recorder=$!
sleep 1
mark rec

if [ "$kind" = fast ]; then
  setsid xfce4-terminal --disable-server --hide-menubar --hide-toolbar --hide-scrollbar \
    --geometry=104x18+70+260 --font="DejaVu Sans Mono 22" \
    --execute "$home/term-replay.sh" >/tmp/term.log 2>&1 </dev/null &
  sleep 6.5
  mark terminal-done
  frame f0-terminal.png
fi

mark load-start
launch
bun "$home/demo/boxact.mjs" 'ready:120000'
mark load-ready
sleep 2
frame "f1-$kind-loaded.png"

pos=$(xdotool getmouselocation | tr ' ' '\n' |
  awk -F: '$1=="x"{x=$2} $1=="y"{y=$2} END{print x","y}')
bun "$home/demo/boxact.mjs" "glide:$pos;$handle" 'wait:1200'
mark drag-ready
frame "f2-$kind-ready.png"

bun "$home/demo/measure4.js" 14 > "$home/samples-$kind.jsonl" &
measurer=$!
mark drag-start
DRAG_DELAY=0.02 DRAG_SETTLE=0.1 DRAG_HOLD=$hold \
  bun "$home/demo/boxact.mjs" "$drag"
mark drag-end
wait $measurer
sleep 3
frame "f3-$kind-end.png"
mark tail

kill -INT $recorder
wait $recorder
mark done
echo "recorded $take"
cat "$marks"
