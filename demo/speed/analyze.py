#!/usr/bin/env python3
"""Median fps and round trip inside a mark window of a take."""
import json
import statistics
import sys

marks_path, samples_path, start_mark, end_mark = sys.argv[1:5]

marks = {}
for line in open(marks_path):
    name, _, ts = line.partition("\t")
    marks[name.strip()] = float(ts)

lo = marks[start_mark]
hi = marks[end_mark]
samples = [json.loads(line) for line in open(samples_path) if line.strip()]
inside = [s for s in samples if lo <= s["timestamp"] / 1000 <= hi]


def median(key, keep_all=False):
    values = [s.get(key) for s in inside if s.get(key) is not None]
    if not keep_all:
        values = [v for v in values if v]
    if not values:
        return None
    return round(statistics.median(values), 1)


print(json.dumps({
    "window_seconds": round(hi - lo, 2),
    "samples": len(inside),
    "fps": median("fps"),
    "decodedFps": median("decodedFps"),
    "rttMs": median("rttMs", keep_all=True),
    "rttMax": max((s.get("rttMs") or 0) for s in inside) if inside else None,
    "route": sorted({s.get("route") for s in inside if s.get("route")}),
    "protocol": sorted({s.get("protocol") for s in inside if s.get("protocol")}),
    "source": sorted({tuple(s["source"]) for s in inside if s.get("source")}),
}, indent=2))
