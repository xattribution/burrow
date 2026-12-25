#!/bin/sh
# Pictures of every screen of the app on a simulator, for looking at them: light and dark,
# large type, without transparency. They come to build/tour/<name of the simulator>.
#   apple/tour.sh "iPhone 18 Pro" light dark large solid
#   apple/tour.sh "iPhone Duo" folded open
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
  python3 - "$D" <<'P'
import json,os,re,sys
d=sys.argv[1]
for t in json.load(open(d+'/new/manifest.json')):
    for a in t['attachments']:
        n=a['suggestedHumanReadableName'].rsplit('_',2)[0]
        if re.match(r'(\w+ )?\d+ [a-z]',n): os.replace(d+'/new/'+a['exportedFileName'], d+'/'+n+'.png')
P
}
if [ ! -f "$D/in" ]; then
  xcrun simctl uninstall "$PHONE" com.netspline.app || true
  xcrun simctl keychain "$PHONE" add-root-cert "$HERE/build/server/cert.pem"
  run PhoneTests/test1SignInAndBeApproved
  touch "$D/in"
fi
for M in "$@"; do
  xcrun simctl ui "$PHONE" appearance "$([ "$M" = dark ] && echo dark || echo light)"
  xcrun simctl ui "$PHONE" content_size "$([ "$M" = large ] && echo accessibility-large || echo large)"
  xcrun simctl spawn "$PHONE" defaults write com.apple.Accessibility EnhancedBackgroundContrastEnabled -bool "$([ "$M" = solid ] && echo YES || echo NO)"
  H=180; [ "$M" != folded ] || H=0
  run TourTests/testTour TEST_RUNNER_TOUR="$M" TEST_RUNNER_HINGE=$H
done
