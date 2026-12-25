#!/bin/sh
# Pictures of every screen of the app on a simulator, for looking at them: light and dark,
# large type, without transparency. They come to build/tour/<name of the simulator>.
#   apple/tour.sh "iPhone 18 Pro" light dark large solid
#   apple/tour.sh "iPhone Duo" folded open
#   apple/tour.sh "iPhone 18 Pro" many pictures audit away     # LookTests
# The server of the scene is started when none runs: test-server.sh stop ends it.
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
PHONE=$1; shift
D="$HERE/build/tour/$PHONE"
mkdir -p "$D"
curl -sfk https://127.0.0.1:48823/healthz > /dev/null || { "$HERE/test-server.sh" scene; rm -f "$HERE/build/tour"/*/in; }
xcrun simctl bootstatus "$PHONE" -b > /dev/null
run() { # test, more settings
  T=$1; shift
  rm -rf "$HERE/build/tour.xcresult"
  env "$@" xcodebuild test-without-building -project "$HERE/Netspline.xcodeproj" -scheme Netspline -derivedDataPath "$HERE/build/dd" -resultBundlePath "$HERE/build/tour.xcresult" \
    -destination "platform=iOS Simulator,name=$PHONE" -only-testing:"UITests/$T" > "$D/log" 2>&1 || { echo "$T: not everything was found"; grep -E 'error:' "$D/log" | sort -u | head -8; }
  rm -rf "$D/new"
  xcrun xcresulttool export attachments --path "$HERE/build/tour.xcresult" --output-path "$D/new" > /dev/null
  python3 "$HERE/pictures.py" "$D"
}
if [ ! -f "$D/in" ]; then
  xcrun simctl uninstall "$PHONE" com.netspline.app || true
  xcrun simctl keychain "$PHONE" add-root-cert "$HERE/build/server/cert.pem"
  run PhoneTests/test1SignInAndBeApproved
  grep -q "TEST EXECUTE SUCCEEDED" "$D/log" || exit 1
  touch "$D/in"
fi
for M in "$@"; do
  case $M in
    many) run LookTests/testMany; grep -E '^TOOK|error:' "$D/log" | sort -u; continue ;;
    pictures) run LookTests/testPictures; grep "^CLOSE" "$D/log" || true; continue ;;
    audit) run LookTests/testAudit; grep '^AUDIT' "$D/log" | sort | uniq -c; continue ;;
    away) # stops the server's processes without ending them, as a line that went dead
      F="$HERE/build/away"; rm -f "$F"
      (while [ ! -f "$F" ]; do sleep 1; done; kill -STOP $(cat "$HERE/build/server/pid")) & W=$!
      run LookTests/testAway TEST_RUNNER_AWAY="$F"
      kill $W 2>/dev/null || true; kill -CONT $(cat "$HERE/build/server/pid"); continue ;;
  esac
  "$HERE/knock.sh" > /dev/null & K=$!
  T=testTour; case $M in rest-*) T=testRest; M=${M#rest-} ;; esac
  xcrun simctl ui "$PHONE" appearance "$([ "$M" = dark ] && echo dark || echo light)"
  xcrun simctl ui "$PHONE" content_size "$([ "$M" = large ] && echo accessibility-large || echo large)"
  xcrun simctl spawn "$PHONE" defaults write com.apple.Accessibility EnhancedBackgroundContrastEnabled -bool "$([ "$M" = solid ] && echo YES || echo NO)"
  H=180; [ "$M" != folded ] || H=0
  run TourTests/$T TEST_RUNNER_TOUR="$M" TEST_RUNNER_HINGE=$H
  kill $K 2>/dev/null || true; wait $K || true
done
