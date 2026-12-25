#!/bin/sh
# Photo backup, sharing from the Photos app, and approving another device: MoreTests on a
# simulator where tour.sh has signed in. The other device is a second simulator.
#   apple/more.sh "iPhone 18 Pro" [photos] [share] [approve "iPad Pro 11-inch (M5)"]
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
PHONE=$1; shift
D="$HERE/build/tour/$PHONE"
test_() { # simulator, test, settings...
  S=$1; T=$2; shift 2; R="$HERE/build/more-$(echo "$S" | tr -c 'A-Za-z0-9\n' _).xcresult"; O="$HERE/build/tour/$S"; mkdir -p "$O"
  rm -rf "$R" "$O/new"
  ST=0; env "$@" xcodebuild test-without-building -project "$HERE/Netspline.xcodeproj" -scheme Netspline -derivedDataPath "$HERE/build/dd" -resultBundlePath "$R" \
    -destination "platform=iOS Simulator,name=$S" -only-testing:"UITests/$T" > "$O/log-more" 2>&1 || ST=$?
  [ $ST = 0 ] && echo "$T: passed" || { echo "$T: failed"; grep -E 'error:' "$O/log-more" | sort -u | head -5; }
  xcrun xcresulttool export attachments --path "$R" --output-path "$O/new" > /dev/null
  python3 "$HERE/pictures.py" "$O"
  return $ST
}
xcrun simctl ui "$PHONE" content_size large
xcrun simctl ui "$PHONE" appearance light
while [ $# -gt 0 ]; do
  case $1 in
    photos) xcrun simctl privacy "$PHONE" reset photos com.netspline.app; test_ "$PHONE" MoreTests/testPhotoBackup TEST_RUNNER_PHOTOS="$HERE/build/server/data/Family" || true ;;
    film) test_ "$PHONE" MoreTests/testFilmAndMusic || true ;;
    copy) test_ "$PHONE" MoreTests/testTransfer || true ;;
    ai) test_ "$PHONE" MoreTests/testAnswerAnAI || true ;;
    notes) test_ "$PHONE" MoreTests/testNotifications || true ;;
    share) test_ "$PHONE" MoreTests/testShareFromPhotos TEST_RUNNER_PHOTOS="$HERE/build/server/data/Family" || true ;;
    approve)
      shift; F="$HERE/build/digits"; rm -f "$F"
      xcrun simctl bootstatus "$1" -b > /dev/null; xcrun simctl uninstall "$1" com.netspline.app || true
      xcrun simctl keychain "$1" add-root-cert "$HERE/build/server/cert.pem"
      S=https://localhost:48824; web() { curl -sk -b "$HERE/build/server/cookies" "$S$1" ${2:+"$2" "$3"} -H "Origin: $S" -H 'X-Burrow: 1'; }
      for J in $(web /api/app/state | python3 -c 'import json,sys; print(*[j["id"] for j in json.load(sys.stdin)["joins"]])'); do web "/api/app/joins/$J" -X DELETE > /dev/null; done # of a run that broke off
      test_ "$PHONE" MoreTests/testApprove TEST_RUNNER_DIGITS="$F" &
      test_ "$1" PhoneTests/test1SignInAndBeApproved TEST_RUNNER_DIGITS="$F" && touch "$HERE/build/tour/$1/in" || true
      wait || true ;;
  esac
  shift
done
