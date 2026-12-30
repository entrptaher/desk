#!/bin/bash
# Drive one recorded take of the Desk demo, one phase per subcommand so a take
# can be stepped and inspected:
#   profile          write the iTerm2 profile used for the visible terminal
#   term             open the visible terminal window (before recording)
#   record [secs]    start the region recorder in a second, off-frame window
#   type <command>   type the command character by character and press Return
#   link             save the printed link to $TAKE/link (mode 600, never echoed)
#   browser          open the link in the capture browser and start the stream
#   measure [secs]   sample frames per second and round trip time in the browser
#   stop             finish the recording
#   mark <label>     note a moment in $TAKE/marks, for cutting the video later
#   close            close the terminal windows this script opened
# The printed link controls the desktop, so it only ever goes to $TAKE/link.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
take=${TAKE:-/tmp/desk-take}
work=${WORK:-$HOME/desk}
bounds=${BOUNDS:-0, 30, 1920, 1110}
hidden=${HIDDEN_BOUNDS:-2000, 100, 2540, 420}
region=${REGION:-0 30 1920 1080}
recorder=${RECORDER:-$take/deskrec}
cursor=${CURSOR:-$take/cursor}
bun=${BUN:-$(command -v bun || echo "$HOME/.bun/bin/bun")}
mkdir -p "$take"
chmod 700 "$take"

window() { cat "$take/$1.id"; }
marks() { printf '%s\t%s\n' "$1" "$(perl -MTime::HiRes=time -e 'printf "%.3f", time')" >> "$take/marks"; }

case ${1:-} in
profile)
  python3 "$here/iterm-profile.py" "$work"
  ;;

term)
  osascript > "$take/term.id" <<EOF
tell application "iTerm"
  activate
  set w to (create window with profile "DeskDemo")
  set bounds of w to {$bounds}
  delay 0.5
  set bounds of w to {$bounds}
  tell current session of w to write text "cd $work && export PATH=\"$HOME/.local/bin:\$PATH\"; clear" newline true
  return id of w
end tell
EOF
  echo "terminal window $(window term)"
  ;;

record)
  cat > "$take/start-rec.sh" <<EOF
#!/bin/sh
echo \$\$ > "$take/deskrec.pid"
exec "$recorder" "$take/take.mov" $region 60 ${2:-0} > "$take/deskrec.log" 2>&1
EOF
  chmod +x "$take/start-rec.sh"
  rm -f "$take/deskrec.log" "$take/deskrec.pid"
  "$cursor" glide 2200 1300 6 10 || true
  osascript > "$take/rec.id" <<EOF
tell application "iTerm"
  set w to (create window with profile "DeskDemo")
  set bounds of w to {$hidden}
  tell current session of w to write text "$take/start-rec.sh" newline true
  return id of w
end tell
EOF
  for _ in $(seq 120); do
    if grep -q '^recording ' "$take/deskrec.log" 2>/dev/null; then break; fi
    sleep 0.25
  done
  cat "$take/deskrec.log"
  marks record-start
  ;;

type)
  marks type-start
  osascript <<EOF
tell application "iTerm"
  activate
  select (window id $(window term))
  delay 0.6
  tell current session of window id $(window term)
    repeat with c in (characters of "$2")
      write text (c as text) newline false
      delay ((random number from 4 to 9) / 100)
    end repeat
    delay 0.5
    write text "" newline true
  end tell
end tell
EOF
  marks type-done
  ;;

link)
  contents=$(osascript <<EOF
tell application "iTerm" to return contents of current session of window id $(window term)
EOF
)
  link=$(printf '%s\n' "$contents" | grep -oE 'https://[A-Za-z0-9.-]+/#[A-Za-z0-9._~%-]+' | tail -1)
  if [[ -z $link ]]; then echo "no link on screen yet" >&2; exit 1; fi
  printf '%s\n' "$link" > "$take/link"
  chmod 600 "$take/link"
  echo "link saved to $take/link (${#link} characters)"
  ;;

browser)
  WIDTH=1920 HEIGHT=1080 SCALE=2 "$here/launch-chrome.sh"
  DPR_OVERRIDE=1 TRIES=25 "$bun" "$here/open-desk.mjs" "$take/link" "$take/browser.png"
  ;;

measure)
  CDP_PORT=9333 "$bun" "$here/../measure.js" "${2:-30}" > "$take/samples.jsonl"
  ;;

stop)
  kill -INT "$(cat "$take/deskrec.pid")"
  for _ in $(seq 240); do
    if grep -q '^wrote ' "$take/deskrec.log" 2>/dev/null; then break; fi
    sleep 0.25
  done
  tail -2 "$take/deskrec.log"
  ;;

close)
  for name in term rec; do
    [[ -f $take/$name.id ]] || continue
    osascript <<EOF
tell application "iTerm"
  try
    close (window id $(window "$name"))
  end try
end tell
EOF
    rm -f "$take/$name.id"
  done
  ;;

*)
  sed -n '2,14p' "$0" >&2
  exit 2
  ;;
esac
