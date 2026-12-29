#!/usr/bin/env bash
# Build from the current checkout. The launchers look for the installer beside them.
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p dist
for arch in amd64 arm64; do
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -buildvcs=false -trimpath \
        -ldflags='-s -w' -o "dist/desk-linux-$arch" .
done
tools/bundle.sh dist
install -m 755 tools/desk-mac tools/desk-instabox dist/
