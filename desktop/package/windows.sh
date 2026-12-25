#!/bin/sh
# Makes dist/windows/<Name>-Setup.exe, on Windows in Git Bash (or on Linux, to check it):
#   desktop/package/windows.sh 1.0.0
# To sign, set SIGN to a program or script that signs the files it is given and fails if
# it can't. It gets every program inside the installer, the uninstaller and the installer
# itself. Nothing about the signing account belongs in this repository.
set -eu
V=$1
HERE=$(cd "$(dirname "$0")" && pwd)
ROOT=$(cd "$HERE/../.." && pwd)
D="$ROOT/dist/windows"
eval "$(sh "$HERE/names.sh")"
rm -rf "$D"
mkdir -p "$D"
cd "$ROOT"
CGO_ENABLED=0 GOOS=windows go build -tags nowiki -trimpath -ldflags "-s -w -X main.version=$V" -o "$D/$APP_SLUG-node.exe" .
(cd desktop && GOOS=windows go build -tags production -trimpath -ldflags "-s -w -H windowsgui" -o "$D/$APP_NAME.exe" .)
[ -z "${TETHER:-}" ] || cp "$TETHER" "$D/$APP_SLUG-tether.exe"

NSIS=$(command -v makensis || true)
[ -n "$NSIS" ] || NSIS="/c/Program Files (x86)/NSIS/makensis.exe"
win() { if command -v cygpath > /dev/null; then cygpath -w "$1"; else echo "$1"; fi; }
set -- "-DVERSION=$V" "-DDIST=$(win "$D")"
if [ -n "${SIGN:-}" ]; then
  for f in "$D"/*.exe; do "$SIGN" "$f"; done
  # NSIS makes the uninstaller itself and hands it to this one
  if command -v cygpath > /dev/null; then
    printf '@"%s" "%s" "%%~1"\r\n@exit /b %%ERRORLEVEL%%\r\n' "$(cygpath -w "$(command -v bash)")" "$(cygpath -u "$SIGN")" > "$D/sign.cmd"
    set -- "$@" "-DSIGNER=$(win "$D/sign.cmd")"
  else
    set -- "$@" "-DSIGNER=$SIGN"
  fi
fi
cd "$HERE"
MSYS_NO_PATHCONV=1 "$NSIS" "$@" windows.nsi
rm -f "$D/sign.cmd"
[ -z "${SIGN:-}" ] || "$SIGN" "$D/$APP_NAME-Setup.exe"
