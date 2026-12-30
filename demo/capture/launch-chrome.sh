#!/bin/bash
# Start a throwaway Chrome with a loopback-only debugging port for the capture.
# It never touches the signed-in profile. WIDTH/HEIGHT are the window size in
# points; the viewport is the window minus the browser chrome.
set -euo pipefail
profile=${PROFILE:-/tmp/desk-capture-profile}
port=${CDP_PORT:-9333}
width=${WIDTH:-1920}
height=${HEIGHT:-1167}
scale=${SCALE:-1}
pkill -f "user-data-dir=$profile" 2>/dev/null || true
sleep 1
rm -rf "$profile"
open -na "Google Chrome" --args \
  --user-data-dir="$profile" \
  --remote-debugging-port="$port" \
  --remote-debugging-address=127.0.0.1 \
  --no-first-run --no-default-browser-check \
  --force-device-scale-factor="$scale" \
  --autoplay-policy=no-user-gesture-required \
  --disable-features=Translate,MediaRouter \
  --window-position=0,30 --window-size="$width,$height" \
  about:blank
for _ in $(seq 40); do
  if curl -s --max-time 2 "http://127.0.0.1:$port/json/version" >/dev/null 2>&1; then
    echo "chrome ready on 127.0.0.1:$port (window ${width}x${height}, scale ${scale})"
    exit 0
  fi
  sleep 0.5
done
echo "chrome did not open the debugging port" >&2
exit 1
