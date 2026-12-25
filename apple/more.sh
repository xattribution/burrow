#!/bin/sh
# Photo backup, sharing from the Photos app, and approving another device: MoreTests on a
# simulator where tour.sh has signed in. The other device is that of knock.sh.
#   apple/more.sh "iPhone 18 Pro" [photos] [share] [approve] [film] [copy] [ai] [notes]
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
    copy) # of something that takes a while
      F="$HERE/build/server/data/Films/The long film.bin"; mkfile -n 8g "$F"
      test_ "$PHONE" MoreTests/testTransfer || true
      rm -f "$F" "$HERE/build/server/data2/Video editing/"* ;;
    ai) test_ "$PHONE" MoreTests/testAnswerAnAI || true ;;
    notes) test_ "$PHONE" MoreTests/testNotifications || true ;;
    share) test_ "$PHONE" MoreTests/testShareFromPhotos TEST_RUNNER_PHOTOS="$HERE/build/server/data/Family" || true ;;
    approve)
      "$HERE/knock.sh" > /dev/null & K=$!
      test_ "$PHONE" MoreTests/testApprove TEST_RUNNER_DIGITS="$HERE/build/digits" || true
      kill $K; wait $K || true ;;
  esac
  shift
done
