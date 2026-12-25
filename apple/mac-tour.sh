#!/bin/sh
# Pictures of every screen of the Mac app, light and dark, in build/mac-tour, and a check of
# what can be done with files. Works over SSH too. The app gets a home folder of its own.
#   apple/mac-tour.sh [keep]      keep: stay signed in from the last time
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
APP="$HERE/build/dd/Build/Products/Debug/Netspline.app"
OUT="$HERE/build/mac-tour" H="$HERE/build/mac-home" S=https://localhost:48824 D="$HERE/build/server"
rm -f "$HERE/build/netspline-node" # one that trusts the server of the tests: that takes Go 1.27
(cd "$HERE/.." && CGO_ENABLED=0 go build -trimpath -o "$HERE/build/netspline-node" .)
xcodebuild -quiet -project "$HERE/Netspline.xcodeproj" -scheme 'Netspline Mac' -derivedDataPath "$HERE/build/dd" -destination 'generic/platform=macOS' CODE_SIGN_IDENTITY=- CODE_SIGN_STYLE=Manual DEVELOPMENT_TEAM= PRODUCT_BUNDLE_IDENTIFIER=com.netspline.desktop.tour build
rm -rf "$OUT"; mkdir -p "$OUT"
trap 'defaults delete com.netspline.desktop.tour 2> /dev/null || true' EXIT # the settings are the only thing that home doesn't hold
if [ "${1:-}" != keep ]; then
  "$HERE/test-server.sh" scene
  rm -rf "$H"; mkdir -p "$H/Desktop" "$H/Documents/Taxes" "$H/Downloads" "$H/Pictures" "$H/Movies" "$H/Library"
  cp "$HERE/build/pictures/"*.jpg "$H/Pictures/" 2>/dev/null || true
  echo 'buy milk' > "$H/Documents/Shopping.txt"
fi
"$HERE/knock.sh" > /dev/null & K=$!
trap 'kill $K; defaults delete com.netspline.desktop.tour 2> /dev/null || true' EXIT
CODE=$(curl -sSfk -b "$D/cookies" $S/api/app/invites -H "Origin: $S" -H 'X-Burrow: 1' -H 'Content-Type: application/json' -d '{"hours":1}' | sed 's/.*"code":"\([^"]*\)".*/\1/')
HOME="$H" CFFIXED_USER_HOME="$H" TOUR_CODE="$CODE" NETSPLINE_SERVER=$S GODEBUG=x509sslcertoverrideplatform=1 SSL_CERT_FILE="$D/cert.pem" \
  "$APP/Contents/MacOS/Netspline" --tour "$OUT" 2> "$OUT/log" | tee "$OUT/said"
! grep -q 'WRONG\|FAILED' "$OUT/said"
