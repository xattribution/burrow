#!/bin/sh
# The app on a simulator, used by PhoneTests against a server on this Mac. Pictures of each
# step come to build/pictures-of-tests. Run build-go.sh sim first.
#   apple/simulator.sh ["iPhone 18 Pro"] [test name]
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
PHONE=${1:-iPhone 18 Pro}
"$HERE/test-server.sh" both
trap '"$HERE/test-server.sh" stop' EXIT
xcrun simctl bootstatus "$PHONE" -b > /dev/null
xcrun simctl uninstall "$PHONE" com.netspline.app || true
xcrun simctl keychain "$PHONE" add-root-cert "$HERE/build/server/cert.pem"
R="$HERE/build/tests.xcresult"
rm -rf "$R" "$HERE/build/pictures-of-tests"
STATUS=0
TEST_RUNNER_MAIL="$HERE/build/server/mail" xcodebuild test -project "$HERE/Netspline.xcodeproj" -scheme Netspline -derivedDataPath "$HERE/build/dd" -resultBundlePath "$R" \
  -destination "platform=iOS Simulator,name=$PHONE" -only-testing:"UITests/PhoneTests${2:+/$2}" || STATUS=$?
xcrun xcresulttool export attachments --path "$R" --output-path "$HERE/build/pictures-of-tests" > /dev/null || true
exit $STATUS
