#!/usr/bin/env python3
"""Write the iTerm2 dynamic profile used for the recorded terminal.

It is the user's default profile with a large font, no transparency and the
dark colour variant, so the terminal stays legible in a 1080p frame. The file
is additive: delete it to remove the profile again.

Usage: iterm-profile.py [working directory]
"""
import json
import pathlib
import plistlib
import sys

DARK_SUFFIX = " (Dark)"
SKIP = {
    "Guid", "Name", "Description", "Default Bookmark", "Keyboard Map", "Jobs to Ignore",
    "Columns", "Rows", "Working Directory", "Normal Font", "Non Ascii Font", "Transparency",
    "Blur", "Disable Window Resizing", "Background Image Location", "Shortcut",
    "Use Separate Colors for Light and Dark Mode",
}


def main() -> None:
    home = pathlib.Path.home()
    plist = plistlib.loads((home / "Library/Preferences/com.googlecode.iterm2.plist").read_bytes())
    bookmarks = plist.get("New Bookmarks", [])
    guid = plist.get("Default Bookmark Guid")
    base = next((b for b in bookmarks if b.get("Guid") == guid), bookmarks[0])

    profile = {}
    for key, value in base.items():
        if key in SKIP or key.endswith(DARK_SUFFIX):
            continue
        dark = base.get(key + DARK_SUFFIX)
        profile[key] = dark if dark is not None else value

    profile.update({
        "Name": "DeskDemo",
        "Guid": "desk-demo-4b1f0c2a",
        "Description": "Desk demo take",
        "Normal Font": "Monaco 24",
        "Non Ascii Font": "Monaco 24",
        "Transparency": 0.0,
        "Blur": False,
        "Disable Window Resizing": False,
        "Use Separate Colors for Light and Dark Mode": False,
        "Columns": 130,
        "Rows": 36,
        "Working Directory": sys.argv[1] if len(sys.argv) > 1 else str(home),
    })

    # iTerm2 ignores what it cannot read, but a key with an unsupported value
    # would drop the whole profile, so anything unserialisable is left out.
    for key in list(profile):
        try:
            json.dumps(profile[key])
        except (TypeError, ValueError):
            del profile[key]

    out = home / "Library/Application Support/iTerm2/DynamicProfiles/desk-demo.json"
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps({"Profiles": [profile]}, indent=2) + "\n")
    print(out)


main()
