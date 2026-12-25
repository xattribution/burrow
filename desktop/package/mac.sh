#!/bin/sh
# Makes <Name>.app and <Name>.dmg: the app from ../../apple, which needs Xcode, around the
# programs in dist/mac (<name>-node, maybe <name>-tether). The name comes from ../main.go. Signs with MAC_IDENTITY ("Developer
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
mkdir -p "$D/dmg" "$HERE/../../apple/build"
cp "$D/$N-node" "$HERE/../../apple/build/$N-node"
# Xcode doesn't open the package without this, though only the iPhone app has it inside
[ -f "$HERE/../../apple/NetsplineKit/Go/NetsplineGo.xcframework/Info.plist" ] || sh "$HERE/../../apple/build-go.sh" mac
DD=$(cd "$D" && pwd)/xcode
xcodebuild -quiet -project "$HERE/../../apple/$APP_NAME.xcodeproj" -scheme "$APP_NAME Mac" -configuration Release -destination 'generic/platform=macOS' \
  -derivedDataPath "$DD" ARCHS='arm64 x86_64' ONLY_ACTIVE_ARCH=NO MARKETING_VERSION="$V" CURRENT_PROJECT_VERSION="$V" CODE_SIGNING_ALLOWED=NO build
cp -R "$DD/Build/Products/Release/$APP_NAME.app" "$APP"
[ ! -f "$D/$N-tether" ] || cp "$D/$N-tether" "$APP/Contents/MacOS/"
[ "$(plutil -extract CFBundleIdentifier raw "$APP/Contents/Info.plist")" = "$APP_ID" ] || { echo "the app has another ID than desktop/main.go" >&2; exit 1; }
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
