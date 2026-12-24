#!/bin/sh
# Makes the programs for people who send files with a code, one file each, in dist/send.
# It builds anywhere, except the window for the Mac, which only a Mac can sign:
#   desktop/package/send.sh 1.0.0
# <name>-send.exe has a window. The others are for a terminal; their names end the way
# uname says it, because the page behind a link gets them with one line for all systems.
# A Connect server offers what is in the folder BURROW_CONNECT_PROGRAMS names.
# CONNECT is the server of codes that name none, the same as in the app's own build.
# SIGN signs the Windows files, as in windows.sh. For the Mac see send-mac.sh.
set -eu
V=$1
HERE=$(cd "$(dirname "$0")" && pwd)
cd "$HERE/../.."
eval "$(sh "$HERE/names.sh")"
D=$PWD/dist/send
rm -rf "$D"
mkdir -p "$D"
LD="-s -w -X main.version=$V -X main.connectURL=${CONNECT:-}"
# HTTP/2 is never used, and leaving it out makes the files smaller
(cd desktop && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -tags production,nethttpomithttp2 -trimpath -ldflags "$LD -H windowsgui" -o "$D/$APP_SLUG-send.exe" ./send)
build() {
  CGO_ENABLED=0 GOOS=$1 GOARCH=$2 go build -tags nethttpomithttp2 -trimpath -ldflags "$LD" -o "$D/$APP_SLUG-send-$3" ./cmd/burrow-send
}
build windows amd64 terminal.exe
build linux amd64 Linux-x86_64
build linux arm64 Linux-aarch64
build darwin arm64 Darwin-arm64
build darwin amd64 Darwin-x86_64
if [ -n "${SIGN:-}" ]; then for f in "$D"/*.exe; do "$SIGN" "$f"; done; fi
ls -l "$D"
