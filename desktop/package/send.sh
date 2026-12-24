#!/bin/sh
# Makes the small program for people who send files with a code, one file per system,
# in dist/send. It builds anywhere:
#   desktop/package/send.sh 1.0.0
# CONNECT is the server of codes that name none, the same as in the app's own build.
# SIGN signs the Windows file, as in windows.sh. A Mac file needs signing and notarizing on
# a Mac; unsigned it only starts after "Open Anyway" in the system settings.
set -eu
V=$1
HERE=$(cd "$(dirname "$0")" && pwd)
cd "$HERE/../.."
eval "$(sh "$HERE/names.sh")"
D=dist/send
rm -rf "$D"
mkdir -p "$D"
build() {
  # HTTP/2 is never used, and leaving it out makes the file smaller
  CGO_ENABLED=0 GOOS=$1 GOARCH=$2 go build -tags nethttpomithttp2 -trimpath -ldflags "-s -w -X main.version=$V -X main.connectURL=${CONNECT:-}" -o "$D/$APP_SLUG-send$3" ./cmd/burrow-send
}
build windows amd64 .exe
build darwin arm64 -mac
build darwin amd64 -mac-intel
build linux amd64 -linux
build linux arm64 -linux-arm64
[ -z "${SIGN:-}" ] || "$SIGN" "$D/$APP_SLUG-send.exe"
ls -l "$D"
