#!/bin/sh
# Makes <Name>.app and <Name>.dmg from dist/mac (<Name>, <name>-node, maybe
# <name>-tether). The name comes from ../main.go. Signs with MAC_IDENTITY ("Developer
# ID Application: …") and notarizes with MAC_NOTARY_PROFILE when they are set. Without
# them the app is only signed for this Mac, and others will refuse to open it.
# MAC_KEYCHAIN names the keychain that holds the notary profile, if not the usual one.
#   desktop/package/mac.sh 1.0.0 dist/mac
set -eu
V=$1
D=$2
HERE=$(cd "$(dirname "$0")" && pwd)
eval "$(sh "$HERE/names.sh")"
N=$APP_SLUG
APP="$D/$APP_NAME.app"
rm -rf "$APP" "$D/dmg" "$D/$APP_NAME.dmg"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources" "$D/dmg"
cp "$D/$APP_NAME" "$D/$N-node" "$APP/Contents/MacOS/"
[ ! -f "$D/$N-tether" ] || cp "$D/$N-tether" "$APP/Contents/MacOS/"
cp "$HERE/../build/app.icns" "$APP/Contents/Resources/"
cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleName</key><string>$APP_NAME</string>
  <key>CFBundleIdentifier</key><string>$APP_ID</string>
  <key>CFBundleExecutable</key><string>$APP_NAME</string>
  <key>CFBundleIconFile</key><string>app</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$V</string>
  <key>CFBundleVersion</key><string>$V</string>
  <key>LSMinimumSystemVersion</key><string>12.0</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSAppTransportSecurity</key><dict><key>NSAllowsLocalNetworking</key><true/></dict>
  <key>NSLocalNetworkUsageDescription</key><string>$APP_NAME connects your devices directly when they are on the same network.</string>
  <key>NSDesktopFolderUsageDescription</key><string>So you can share folders on your Desktop with your other devices.</string>
  <key>NSDocumentsFolderUsageDescription</key><string>So you can share folders in Documents with your other devices.</string>
  <key>NSDownloadsFolderUsageDescription</key><string>So you can save files here and share this folder with your other devices.</string>
  <key>NSRemovableVolumesUsageDescription</key><string>So you can share folders on this drive with your other devices.</string>
  <key>CFBundleURLTypes</key><array><dict>
    <key>CFBundleURLName</key><string>$APP_ID</string>
    <key>CFBundleURLSchemes</key><array><string>$N</string></array>
  </dict></array>
</dict></plist>
PLIST
plutil -lint "$APP/Contents/Info.plist"
ID=${MAC_IDENTITY:--}
OPT="--timestamp --options runtime"
[ "$ID" != - ] || OPT=
for f in $N-tether $N-node $APP_NAME; do
  [ ! -f "$APP/Contents/MacOS/$f" ] || codesign --force $OPT --sign "$ID" "$APP/Contents/MacOS/$f"
done
codesign --force $OPT --sign "$ID" "$APP"
codesign --verify --deep --strict "$APP"
cp -R "$APP" "$D/dmg/"
ln -s /Applications "$D/dmg/Applications"
hdiutil create -quiet -volname $APP_NAME -srcfolder "$D/dmg" -format UDZO "$D/$APP_NAME.dmg"
rm -rf "$D/dmg"
if [ -n "${MAC_NOTARY_PROFILE:-}" ]; then
  codesign --force --timestamp --sign "$ID" "$D/$APP_NAME.dmg"
  xcrun notarytool submit "$D/$APP_NAME.dmg" --keychain-profile "$MAC_NOTARY_PROFILE" ${MAC_KEYCHAIN:+--keychain "$MAC_KEYCHAIN"} --wait
  xcrun stapler staple "$D/$APP_NAME.dmg"
  spctl --assess --type open --context context:primary-signature -v "$D/$APP_NAME.dmg" # what another Mac will say
fi
