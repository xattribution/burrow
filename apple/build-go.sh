#!/bin/sh
# Builds the program as a library for iPhone, iPad, their simulator and the Mac's tests:
# NetsplineKit/Go/NetsplineGo.xcframework. Needs Go and Xcode. Run it again after a change
# to the Go code. "node" is the program that runs next to the app on the Mac.
#   apple/build-go.sh [ios|sim|mac|node ...]      only these, for a quicker turn
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
OUT="$HERE/NetsplineKit/Go"
WORK="$HERE/build/go"
[ $# -gt 0 ] || set -- ios sim mac node
mkdir -p "$WORK"
cd "$HERE/.."
one() { # name, GOOS, sdk, clang's target
  SDK=$(xcrun --sdk "$3" --show-sdk-path)
  CLANG=$(xcrun --sdk "$3" --find clang)
  mkdir -p "$WORK/$1"
  CGO_ENABLED=1 GOOS=$2 GOARCH=arm64 CC="$CLANG" \
    CGO_CFLAGS="-isysroot $SDK -target $4 -O2" CGO_LDFLAGS="-isysroot $SDK -target $4" \
    go build -buildmode=c-archive -trimpath -tags applib,nowiki -ldflags "-s -w" -o "$WORK/$1/libnetspline.a" .
}
for x in "$@"; do
  case $x in
    ios) one ios ios iphoneos arm64-apple-ios26.0 ;;
    sim) one sim ios iphonesimulator arm64-apple-ios26.0-simulator ;;
    mac) one mac darwin macosx arm64-apple-macos26.0 ;;
    node) rm -f "$HERE/build/netspline-node"; CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o "$HERE/build/netspline-node" . ;;
    *) echo "unknown: $x" >&2; exit 1 ;;
  esac
done
rm -rf "$OUT/NetsplineGo.xcframework"
ALL=""
for x in ios sim mac; do
  [ ! -f "$WORK/$x/libnetspline.a" ] || ALL="$ALL -library $WORK/$x/libnetspline.a -headers $OUT/include"
done
xcodebuild -create-xcframework $ALL -output "$OUT/NetsplineGo.xcframework"
