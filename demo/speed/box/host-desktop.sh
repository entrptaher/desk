#!/bin/bash
# Start the demo desktop on a display of its own, 1920x1080, so the stream maps
# pixel for pixel onto a full-screen browser. Papirus icons at 48 px, Inter text,
# a plain background and one file manager window to drag.
# Usage: host-desktop.sh [DISPLAY]
set -uo pipefail
display=${1:-:9}
export DISPLAY=$display
home=/data/home

pkill -f "Xvfb $display" || true
pkill -x xfwm4 || true
pkill -x thunar || true
sleep 1

setsid Xvfb "$display" -screen 0 1920x1080x24 -nolisten tcp >/tmp/xvfb.log 2>&1 </dev/null &
sleep 1.5
xsetroot -solid '#1c2029'

mkdir -p "$home/.config/gtk-3.0" "$home/.config/Thunar" "$home/demo-files"
cat > "$home/.config/gtk-3.0/settings.ini" <<'EOF'
[Settings]
gtk-icon-theme-name=Papirus
gtk-theme-name=Adwaita
gtk-font-name=Inter 11
EOF
cat > "$home/.config/Thunar/thunarrc" <<'EOF'
[THUNAR]
last-icon-size=THUNAR_ICON_SIZE_48
last-zoom-level=THUNAR_ZOOM_LEVEL_100_PERCENT
last-view-mode=THUNAR_VIEW_MODE_ICON_VIEW
last-show-hidden=FALSE
last-text-beside-icons=FALSE
EOF

# Files for the window to show: folders and one file of each common type. The
# files carry real headers so the file manager shows the right icon for each.
# Eight items fill the window exactly, so no row is cut off.
mkdir -p "$home/demo-files/Documents" "$home/demo-files/Pictures" "$home/demo-files/Archive"
rm -f "$home/demo-files/song.mp3"
printf 'Meeting notes\n- ship the demo\n' > "$home/demo-files/notes.txt"
printf 'item,cost\nrent,900\nfood,320\n' > "$home/demo-files/budget.csv"
printf '%%PDF-1.4\n1 0 obj<</Type/Catalog>>endobj\ntrailer<</Root 1 0 R>>\n%%%%EOF\n' > "$home/demo-files/report.pdf"
printf '\000\000\000\040ftypmp42\000\000\000\000mp42isom' > "$home/demo-files/clip.mp4"
printf 'P1\n2 2\n1 0\n0 1\n' > "$home/demo-files/photo.pbm"

setsid xfwm4 --compositor=off >/tmp/xfwm4.log 2>&1 </dev/null &
sleep 1.5
setsid thunar "$home/demo-files" >/tmp/thunar.log 2>&1 </dev/null &
sleep 3

id=$(xdotool search --class thunar | tail -1)
xdotool windowmove "$id" 505 330
xdotool windowsize "$id" 460 500
sleep 1

echo "display $display"
xdpyinfo | grep -E "dimensions"
echo "window $id"
xdotool getwindowgeometry "$id"
xwininfo -id "$id" | grep -E "Absolute|Width|Height"
scrot -o "$home/host-desktop.png"
echo "screenshot $home/host-desktop.png"
