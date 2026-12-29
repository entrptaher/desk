#!/bin/sh
# Keep the entry point last so a partial download cannot launch the installer.
install_desk() (
    set -eu
    umask 077
    version=v0.1.0
    case "$(uname -s):$(uname -m)" in
        Linux:x86_64|Linux:amd64)
            arch=amd64
            sha=e90a4ee76b96b57091199a7241d5261344cdde1532959ae0510fe906b0b370e2 ;;
        Linux:aarch64|Linux:arm64)
            arch=arm64
            sha=89934148220526fdbed209de8bb60a5095f46accc4e6f511969ca30a966ace38 ;;
        *) echo 'Desk needs x86-64 or ARM64 Linux with glibc.' >&2; exit 1 ;;
    esac
    dir="${HOME:?Set HOME to your home directory}/.local/bin"
    mkdir -p "$dir"
    bin="$dir/desk"
    if [ -L "$bin" ] || { [ -e "$bin" ] && [ ! -f "$bin" ]; }; then
        echo "Refusing to replace $bin." >&2
        exit 1
    fi
    if [ ! -e "$bin" ]; then
        tmp=$(mktemp "$dir/.desk.XXXXXXXX")
        trap 'rm -f "$tmp"' EXIT
        echo "Downloading Desk $version for Linux $arch…" >&2
        curl --proto '=https' --proto-redir '=https' -fsSL --retry 3 \
            "https://github.com/entrptaher/desk/releases/download/$version/desk-linux-$arch" -o "$tmp"
        printf '%s  %s\n' "$sha" "$tmp" | sha256sum -c - >/dev/null
        chmod 700 "$tmp"
        ln "$tmp" "$bin"
        rm -f "$tmp"
        trap - EXIT
    fi
    if ! printf '%s  %s\n' "$sha" "$bin" | sha256sum -c - >/dev/null 2>&1; then
        echo "A different executable exists at $bin. Left it untouched." >&2
        exit 1
    fi
    exec "$bin" "$@"
)
install_desk "$@"
