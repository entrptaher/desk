#!/bin/sh
# Keep the entry point last so a partial download cannot launch the installer.
install_desk() (
    set -eu
    umask 077
    version=v0.1.3
    case "$(uname -s):$(uname -m)" in
        Linux:x86_64|Linux:amd64)
            arch=amd64
            sha_0_1_0=e90a4ee76b96b57091199a7241d5261344cdde1532959ae0510fe906b0b370e2
            sha_0_1_1=c8bfafd61b0c48072fd468338f47df1817a5d060fd1a636e40e6b28eb17a1e4e
            sha_0_1_2=a4c2110c769996de055879722b5d9718214e48be14490dce82fb0bf4febb1c19
            sha=5845442d7ac33022bb3f1a5677accbe6be2a07c6d4344f6998fb2500f1ed46bc ;;
        Linux:aarch64|Linux:arm64)
            arch=arm64
            sha_0_1_0=89934148220526fdbed209de8bb60a5095f46accc4e6f511969ca30a966ace38
            sha_0_1_1=3fbc15d5600c1f67b8e8f7a0f440837e6368fb57e31c1f98e881c5c02bb4e18e
            sha_0_1_2=dcab49b1d1fa1c22a8bb782bb45b0e337e0d760049554eb4bc92a69d2d46a5b1
            sha=0ef79d1f12708daff49aadc4aac16b6c7c5b3344d92c5fc996b3f5b10969d184 ;;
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
            "$sha"|"$sha_0_1_0"|"$sha_0_1_1"|"$sha_0_1_2") ;;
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
        if [ -n "$current" ]; then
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
