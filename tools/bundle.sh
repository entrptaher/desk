#!/usr/bin/env bash
# Package the two Linux builds in the output directory. No network access.
set -euo pipefail
umask 077
checksum() {
    if command -v sha256sum >/dev/null; then
        sha256sum "$1"
    else
        shasum -a 256 "$1"
    fi
}
cd "${1:-$(dirname "$0")}"
for arch in amd64 arm64; do
    test -s "desk-linux-$arch" && test ! -L "desk-linux-$arch" || exit 1
done
out=Desk-private.sh
tmp=$(mktemp ./.bundle.XXXXXXXX)
trap 'rm -f "$tmp"' EXIT
{
cat <<'HEAD'
#!/bin/sh
# Run this entire file on Linux. Only a complete transfer can start Desk.
set -eu
umask 077
desk_payload() {
    case "$1" in
HEAD
for arch in amd64 arm64; do
    printf "        %s) base64 -d <<'DESK_%s'\n" "$arch" "$arch"
    gzip -n -c < "desk-linux-$arch" | base64 | fold -w 76
    printf '\nDESK_%s\n        ;;\n' "$arch"
done
cat <<'HEAD'
    esac
}
install_desk() {
    case "$(uname -s):$(uname -m)" in
        Linux:x86_64|Linux:amd64)
            arch=amd64
            private=89e638ac0dab7518a194cc4c8f397fc95e0b99cb33152dcfefd871031bfec650
            previous=5845442d7ac33022bb3f1a5677accbe6be2a07c6d4344f6998fb2500f1ed46bc
HEAD
printf '            sha=%s ;;\n' "$(checksum desk-linux-amd64 | cut -d' ' -f1)"
cat <<'HEAD'
        Linux:aarch64|Linux:arm64)
            arch=arm64
            private=7faffded0d2336bf6d9c939482ce0d779a8feed38a965e51edcb5b000f34e6db
            previous=0ef79d1f12708daff49aadc4aac16b6c7c5b3344d92c5fc996b3f5b10969d184
HEAD
printf '            sha=%s ;;\n' "$(checksum desk-linux-arm64 | cut -d' ' -f1)"
cat <<'END'
        *) echo 'Desk requires x86-64 or ARM64 Linux with glibc.' >&2; exit 1 ;;
    esac
    dir="${HOME:?Set HOME}/.local/bin"
    bin="$dir/desk"
    if [ -L "$HOME/.local" ] || [ -L "$dir" ] || [ -L "$bin" ] || { [ -e "$bin" ] && [ ! -f "$bin" ]; }; then
        echo "Refusing to replace $bin." >&2
        exit 1
    fi
    mkdir -p "$dir"
    current=''
    if [ -f "$bin" ]; then
        current=$(sha256sum < "$bin")
        current=${current%% *}
        case "$current" in
            "$sha"|"$previous"|"$private") ;;
            *) echo "A different executable exists at $bin. Left it untouched." >&2; exit 1 ;;
        esac
    fi
    if [ "$current" != "$sha" ]; then
        tmp=$(mktemp "$dir/.desk.XXXXXXXX")
        trap 'rm -f "$tmp"' EXIT
        printf 'Installing private Desk build for Linux %s...\n' "$arch" >&2
        desk_payload "$arch" | gzip -dc > "$tmp"
        actual=$(sha256sum < "$tmp")
        [ "${actual%% *}" = "$sha" ] || { echo 'Desk checksum mismatch.' >&2; exit 1; }
        chmod 700 "$tmp"
        if [ -z "$current" ]; then
            ln "$tmp" "$bin"
            rm -f "$tmp"
        else
            [ ! -L "$bin" ] && [ -f "$bin" ] || exit 1
            check=$(sha256sum < "$bin")
            [ "${check%% *}" = "$current" ] || exit 1
            mv -f "$tmp" "$bin"
        fi
        trap - EXIT
    fi
    [ ! -L "$bin" ] && [ -f "$bin" ] || exit 1
    actual=$(sha256sum < "$bin")
    [ "${actual%% *}" = "$sha" ] || exit 1
    chmod 700 "$bin"
    exec "$bin" "$@"
}
install_desk "$@"
END
} > "$tmp"
chmod 700 "$tmp"
mv -f "$tmp" "$out"
trap - EXIT
checksum "$out"
