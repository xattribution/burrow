#!/bin/sh
# Prints the names the packages use, from the constants in desktop/main.go.
#   eval "$(sh desktop/package/names.sh)"
set -eu
M=$(cd "$(dirname "$0")/.." && pwd)/main.go
get() {
  v=$(sed -n "s/^[[:space:]]*$1 *= \"\([^\"]*\)\".*/\1/p" "$M")
  [ -n "$v" ] || { echo "$1 isn't in $M" >&2; exit 1; }
  echo "$v"
}
name=$(get appName) id=$(get appID) scheme=$(get scheme)
echo "APP_NAME=$name"
echo "APP_ID=$id"
echo "APP_SLUG=${scheme%%:*}"
