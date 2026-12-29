#!/usr/bin/env bash
# Check the generated bundle without running a binary or connecting to a host.
set -euo pipefail
cd "$(dirname "$0")/.."
for file in tools/build.sh tools/bundle.sh dist/desk-instabox dist/desk-mac; do
    test -x "$file"
    bash -n "$file"
done
test -x dist/Desk-private.sh
sh -n dist/Desk-private.sh
for arch in amd64 arm64; do
    sed -n "/^        $arch) base64 -d /,/^DESK_$arch$/p" dist/Desk-private.sh |
        sed '1d;$d' | base64 -d | gzip -dc | cmp - "dist/desk-linux-$arch"
    echo "Verified Linux $arch payload."
done
