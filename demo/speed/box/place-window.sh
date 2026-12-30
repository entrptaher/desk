#!/bin/bash
# Put the demo window back where every take starts from.
# Usage: place-window.sh [X Y]
set -uo pipefail
export DISPLAY=${DISPLAY:-:9}
x=${1:-525}
y=${2:-174}
id=$(xdotool search --class thunar | tail -1)
xdotool windowactivate "$id" 2>/dev/null || true
xdotool windowmove "$id" "$x" "$y"
sleep 0.5
scrot -o /data/home/host-placed.png
xwininfo -id "$id" | grep -E "Absolute"
echo "placed $id at $x,$y"
