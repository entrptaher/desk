#!/usr/bin/env python3
"""Print a recorded launcher session in a terminal.

The host name and the token of the link are printed as dots, so a recording of
this terminal contains no part of the link that controls the desktop.

Usage: replay.py LAUNCH.json "COMMAND" [gap-seconds]
"""
import json
import sys
import time

path, command = sys.argv[1], sys.argv[2]
gap = float(sys.argv[3]) if len(sys.argv) > 3 else 2.5
text = "".join(part for _, part in json.load(open(path)))
lines = [line.strip() for line in text.splitlines() if line.strip()]
link = next(line for line in lines if line.startswith("https://"))
warning = next(line for line in lines if line.startswith("Anyone with this link"))
scheme, _, rest = link.partition("://")
host, _, token = rest.partition("/#")

print("$ ", end="", flush=True)
for character in command:
    print(character, end="", flush=True)
    time.sleep(0.05)
time.sleep(0.4)
print(flush=True)
print("Starting a private desktop...", flush=True)
time.sleep(gap)
print(warning, flush=True)
print(f"{scheme}://{'•' * len(host)}/#{'•' * len(token)}", flush=True)
time.sleep(900)
