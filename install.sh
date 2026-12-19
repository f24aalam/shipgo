#!/bin/sh
# Install the ShipGo CLI from a GitHub Release on Linux.
set -eu

die() {
    printf 'shipgo: %s\n' "$*" >&2
    exit 1
}

download() {
    curl -q -fsSL --proto '=https' --proto-redir '=https' --retry 2 \
        --connect-timeout 15 --max-time 180 -o "$2" "$1"
}

# Keep the entry point last so a truncated pipe cannot start a partial install.
main() {
    [ "$(uname -s)" = Linux ] || die "only Linux is supported"
    case "$(uname -m)" in
        x86_64|amd64) arch=amd64 ;;
        aarch64|arm64) arch=arm64 ;;
        *) die "unsupported architecture: $(uname -m)" ;;
    esac

    for tool in curl sha256sum awk install mktemp; do
        command -v "$tool" >/dev/null 2>&1 || die "missing command: $tool"
    done
    dir=${SHIPGO_INSTALL_DIR:-/usr/local/bin}
    case "$dir" in
        /*) ;;
        *) die "SHIPGO_INSTALL_DIR must be an absolute path" ;;
    esac
    version=${SHIPGO_VERSION:-latest}
    base=https://github.com/f24aalam/shipgo/releases
    case "$version" in
        latest) url=$base/latest/download ;;
        *[!v0-9.]*) die "expected latest or vX.Y.Z" ;;
        *)
            printf '%s\n' "$version" | grep -Eq '^v[0-9]+[.][0-9]+[.][0-9]+$' ||
                die "expected latest or vX.Y.Z"
            url=$base/download/$version ;;
    esac

    elevate=
    if [ "$dir" = /usr/local/bin ] && [ ! -w "$dir" ] && [ "$(id -u)" != 0 ]; then
        command -v sudo >/dev/null 2>&1 || die 'set SHIPGO_INSTALL_DIR="$HOME/.local/bin" for a user install'
        elevate=sudo
    fi

    tmp=$(mktemp -d)
    staged=
    trap 'if [ -n "$staged" ]; then $elevate rm -f -- "$staged"; fi; rm -rf -- "$tmp"' EXIT
    trap 'exit 1' HUP INT TERM
    asset=shipgo-linux-$arch
    printf 'Downloading %s (%s)...\n' "$asset" "$version"
    download "$url/SHA256SUMS" "$tmp/sums"
    download "$url/$asset" "$tmp/$asset"
    expected=$(awk -v name="$asset" 'NF == 2 && $2 == name {print $1}' "$tmp/sums")
    actual=$(sha256sum < "$tmp/$asset")
    [ "$expected" = "${actual%% *}" ] || die "missing or incorrect SHA-256 for $asset"

    # Stage on the destination filesystem so updates replace the executable atomically.
    $elevate mkdir -p -- "$dir"
    staged=$($elevate mktemp -- "$dir/.shipgo.XXXXXXXX")
    $elevate install -m 0755 -- "$tmp/$asset" "$staged"
    $elevate mv -fT -- "$staged" "$dir/shipgo"
    staged=
    printf 'Installed %s/shipgo\n' "$dir"
}

main
