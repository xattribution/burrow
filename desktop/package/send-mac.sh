#!/bin/sh
# Makes the sending program with a window for the Mac, dist/send/<name>-send.dmg, on a Mac:
#   desktop/package/send-mac.sh 1.0.0
# CONNECT is as in send.sh; MAC_IDENTITY, MAC_NOTARY_PROFILE and MAC_KEYCHAIN sign and
# notarize it as in mac.sh. Without them other Macs refuse to open it. Then don't offer it:
# the page gives people a line for the Terminal instead, which needs no signature.
set -eu
V=$1
HERE=$(cd "$(dirname "$0")" && pwd)
cd "$HERE/../.."
eval "$(sh "$HERE/names.sh")"
D=$PWD/dist/send
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
APP="$T/dmg/$APP_NAME Send.app"
mkdir -p "$D" "$APP/Contents/MacOS" "$APP/Contents/Resources"
for a in arm64 amd64; do
  (cd desktop && CGO_ENABLED=1 GOOS=darwin GOARCH=$a CGO_CFLAGS=-mmacosx-version-min=12.0 CGO_LDFLAGS=-mmacosx-version-min=12.0 go build -tags production,nethttpomithttp2 -trimpath -ldflags "-s -w -X main.version=$V -X main.connectURL=${CONNECT:-}" -o "$T/$a" ./send)
done
lipo -create -output "$APP/Contents/MacOS/$APP_SLUG-send" "$T/arm64" "$T/amd64"
cp desktop/build/app.icns "$APP/Contents/Resources/"
cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleName</key><string>$APP_NAME Send</string>
  <key>CFBundleIdentifier</key><string>$APP_ID.send</string>
  <key>CFBundleExecutable</key><string>$APP_SLUG-send</string>
  <key>CFBundleIconFile</key><string>app</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$V</string>
  <key>CFBundleVersion</key><string>$V</string>
  <key>LSMinimumSystemVersion</key><string>12.0</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSLocalNetworkUsageDescription</key><string>Files go straight to the other computer when it is on the same network.</string>
  <key>NSDesktopFolderUsageDescription</key><string>To send the files you chose.</string>
  <key>NSDocumentsFolderUsageDescription</key><string>To send the files you chose.</string>
  <key>NSDownloadsFolderUsageDescription</key><string>To send the files you chose.</string>
  <key>NSRemovableVolumesUsageDescription</key><string>To send the files you chose.</string>
</dict></plist>
PLIST
plutil -lint "$APP/Contents/Info.plist"
ID=${MAC_IDENTITY:--}
OPT="--timestamp --options runtime"
[ "$ID" != - ] || OPT=
codesign --force $OPT --sign "$ID" "$APP"
codesign --verify --deep --strict "$APP"
DMG="$D/$APP_SLUG-send.dmg"
rm -f "$DMG"
hdiutil create -quiet -volname "$APP_NAME Send" -srcfolder "$T/dmg" -format UDZO "$DMG"
if [ -n "${MAC_NOTARY_PROFILE:-}" ]; then
  codesign --force --timestamp --sign "$ID" "$DMG"
  xcrun notarytool submit "$DMG" --keychain-profile "$MAC_NOTARY_PROFILE" ${MAC_KEYCHAIN:+--keychain "$MAC_KEYCHAIN"} --wait
  xcrun stapler staple "$DMG"
  spctl --assess --type open --context context:primary-signature -v "$DMG"
fi
