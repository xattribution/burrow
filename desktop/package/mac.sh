#!/bin/sh
# Makes Burrow.app and Burrow.dmg from dist/mac (Burrow, burrow-node, maybe
# burrow-tether). Signs with MAC_IDENTITY ("Developer ID Application: …") and
# notarizes with MAC_NOTARY_PROFILE when they are set. Without them the app is only
# signed for this Mac, and others will refuse to open it.
#   desktop/package/mac.sh 1.0.0 dist/mac
set -eu
V=$1
D=$2
HERE=$(cd "$(dirname "$0")" && pwd)
APP="$D/Burrow.app"
rm -rf "$APP" "$D/dmg" "$D/Burrow.dmg"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources" "$D/dmg"
cp "$D/Burrow" "$D/burrow-node" "$APP/Contents/MacOS/"
[ ! -f "$D/burrow-tether" ] || cp "$D/burrow-tether" "$APP/Contents/MacOS/"
cp "$HERE/../build/burrow.icns" "$APP/Contents/Resources/"
cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleName</key><string>Burrow</string>
  <key>CFBundleIdentifier</key><string>app.burrow.desktop</string>
  <key>CFBundleExecutable</key><string>Burrow</string>
  <key>CFBundleIconFile</key><string>burrow</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$V</string>
  <key>CFBundleVersion</key><string>$V</string>
  <key>LSMinimumSystemVersion</key><string>12.0</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSAppTransportSecurity</key><dict><key>NSAllowsLocalNetworking</key><true/></dict>
  <key>NSLocalNetworkUsageDescription</key><string>Burrow connects your devices directly when they are on the same network.</string>
  <key>NSDesktopFolderUsageDescription</key><string>So you can share folders on your Desktop with your other devices.</string>
  <key>NSDocumentsFolderUsageDescription</key><string>So you can share folders in Documents with your other devices.</string>
  <key>NSDownloadsFolderUsageDescription</key><string>So you can save files here and share this folder with your other devices.</string>
  <key>NSRemovableVolumesUsageDescription</key><string>So you can share folders on this drive with your other devices.</string>
  <key>CFBundleURLTypes</key><array><dict>
    <key>CFBundleURLName</key><string>app.burrow.desktop</string>
    <key>CFBundleURLSchemes</key><array><string>burrow</string></array>
  </dict></array>
</dict></plist>
PLIST
plutil -lint "$APP/Contents/Info.plist"
ID=${MAC_IDENTITY:--}
OPT="--timestamp --options runtime"
[ "$ID" != - ] || OPT=
for f in burrow-tether burrow-node Burrow; do
  [ ! -f "$APP/Contents/MacOS/$f" ] || codesign --force $OPT --sign "$ID" "$APP/Contents/MacOS/$f"
done
codesign --force $OPT --sign "$ID" "$APP"
codesign --verify --deep --strict "$APP"
cp -R "$APP" "$D/dmg/"
ln -s /Applications "$D/dmg/Applications"
hdiutil create -quiet -volname Burrow -srcfolder "$D/dmg" -format UDZO "$D/Burrow.dmg"
rm -rf "$D/dmg"
if [ -n "${MAC_NOTARY_PROFILE:-}" ]; then
  codesign --force --timestamp --sign "$ID" "$D/Burrow.dmg"
  xcrun notarytool submit "$D/Burrow.dmg" --keychain-profile "$MAC_NOTARY_PROFILE" --wait
  xcrun stapler staple "$D/Burrow.dmg"
fi
