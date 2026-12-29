#!/bin/sh
# Keep the entry point last so a partial download cannot launch the installer.
install_desk() (
    set -eu
    umask 077
    version=v0.1.1
    case "$(uname -s):$(uname -m)" in
        Linux:x86_64|Linux:amd64)
            arch=amd64
            previous=e90a4ee76b96b57091199a7241d5261344cdde1532959ae0510fe906b0b370e2
            sha=c8bfafd61b0c48072fd468338f47df1817a5d060fd1a636e40e6b28eb17a1e4e ;;
        Linux:aarch64|Linux:arm64)
            arch=arm64
            previous=89934148220526fdbed209de8bb60a5095f46accc4e6f511969ca30a966ace38
            sha=3fbc15d5600c1f67b8e8f7a0f440837e6368fb57e31c1f98e881c5c02bb4e18e ;;
        *) echo 'Desk needs x86-64 or ARM64 Linux with glibc.' >&2; exit 1 ;;
    esac
    dir="${HOME:?Set HOME to your home directory}/.local/bin"
    mkdir -p "$dir"
    bin="$dir/desk"
    if [ -L "$bin" ] || { [ -e "$bin" ] && [ ! -f "$bin" ]; }; then
        echo "Refusing to replace $bin." >&2
        exit 1
    fi
    current=''
    if [ -f "$bin" ]; then
        current=$(sha256sum < "$bin")
        current=${current%% *}
        case "$current" in
            "$sha"|"$previous") ;;
            *) echo "A different executable exists at $bin. Left it untouched." >&2; exit 1 ;;
        esac
    fi
    if [ "$current" != "$sha" ]; then
        tmp=$(mktemp "$dir/.desk.XXXXXXXX")
        trap 'rm -f "$tmp"' EXIT
        echo "Downloading Desk $version for Linux $arch..." >&2
        curl --proto '=https' --proto-redir '=https' -fsSL --retry 3 \
            "https://github.com/entrptaher/desk/releases/download/$version/desk-linux-$arch" -o "$tmp"
        printf '%s  %s\n' "$sha" "$tmp" | sha256sum -c - >/dev/null
        chmod 700 "$tmp"
        if [ "$current" = "$previous" ]; then
            mv -f "$tmp" "$bin"
        else
            ln "$tmp" "$bin"
            rm -f "$tmp"
        fi
        trap - EXIT
    fi
    if ! printf '%s  %s\n' "$sha" "$bin" | sha256sum -c - >/dev/null 2>&1; then
        echo "A different executable exists at $bin. Left it untouched." >&2
        exit 1
    fi
    exec "$bin" "$@"
)
install_desk "$@"
