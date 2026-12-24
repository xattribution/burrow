#!/bin/sh
# Upgrading and going back: builds a released version and this one, and runs both on one
# state folder (upgrade_test.go). OLDER is the commit of the release; it must be fetched.
set -e
OLDER=${OLDER:-72d544c}
cd "$(dirname "$0")/.."
D=$(mktemp -d)
trap 'rm -rf "$D"' EXIT
mkdir "$D/src"
git archive "$OLDER" | tar x -C "$D/src"
(cd "$D/src" && CGO_ENABLED=0 go build -o "$D/older" .)
CGO_ENABLED=0 go build -o "$D/newer" .
BURROW_TEST_OLDER="$D/older" BURROW_TEST_NEWER="$D/newer" go test -count=1 -timeout 5m -run '^TestUpgrade$' "$@" .
