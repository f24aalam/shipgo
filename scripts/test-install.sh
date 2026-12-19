#!/bin/sh
# Test the installer offline with fake release files and a temporary destination.
set -eu
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir "$work/tools" "$work/dist"
export SHIPGO_INSTALL_DIR="$work/test bin" DIST="$work/dist"
export PATH="$work/tools:$PATH"
cat > "$work/tools/uname" <<'STUB'
#!/bin/sh
case "$1" in
    -s) echo Linux ;;
    -m) echo "$ARCH" ;;
esac
STUB
cat > "$work/tools/curl" <<'STUB'
#!/bin/sh
set -eu
while [ "$1" != -o ]; do shift; done
[ "${3%/*}" = "https://github.com/f24aalam/shipgo/releases/$EXPECTED_ROUTE" ]
cp "$DIST/${3##*/}" "$2"
STUB
chmod +x "$work/tools/"*
for arch in amd64 arm64; do
    echo "$arch" > "$DIST/shipgo-linux-$arch"
done
(cd "$DIST" && sha256sum shipgo-linux-* > SHA256SUMS)
export ARCH=x86_64 EXPECTED_ROUTE=latest/download SHIPGO_VERSION=latest
sh < install.sh
bin=$SHIPGO_INSTALL_DIR/shipgo
test -x "$bin"
cmp "$bin" "$DIST/shipgo-linux-amd64"
export ARCH=aarch64 EXPECTED_ROUTE=download/v0.1.0 SHIPGO_VERSION=v0.1.0
sh < install.sh
cmp "$bin" "$DIST/shipgo-linux-arm64"
cp "$bin" "$work/original"
echo corrupt > "$DIST/shipgo-linux-arm64"
if sh < install.sh; then exit 1; fi
cmp "$bin" "$work/original"
if ARCH=i686 sh < install.sh; then exit 1; fi
if SHIPGO_VERSION=invalid sh < install.sh; then exit 1; fi
echo 'Installer tests passed'
