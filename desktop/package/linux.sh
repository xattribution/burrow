#!/bin/sh
# Makes <name>_<version>_<arch>.deb from dist/linux (<name>-desktop, <name>-node,
# maybe <name>-tether). The name comes from ../main.go.
#   desktop/package/linux.sh 1.0.0 dist/linux [amd64|arm64]
set -eu
V=$1
D=$2
A=${3:-$(dpkg --print-architecture)}
HERE=$(cd "$(dirname "$0")" && pwd)
eval "$(sh "$HERE/names.sh")"
N=$APP_SLUG
R=$(mktemp -d)
trap 'rm -rf "$R"' EXIT
chmod 755 "$R"
install -Dm755 "$D/$N-desktop" "$R/usr/lib/$N/$N-desktop"
install -Dm755 "$D/$N-node" "$R/usr/lib/$N/$N-node"
[ ! -f "$D/$N-tether" ] || install -Dm755 "$D/$N-tether" "$R/usr/lib/$N/$N-tether"
install -Dm644 "$HERE/../build/icon.svg" "$R/usr/share/icons/hicolor/scalable/apps/$APP_ID.svg"
mkdir -p "$R/usr/bin" "$R/usr/share/applications" "$R/DEBIAN"
ln -s ../lib/$N/$N-desktop "$R/usr/bin/$N-desktop"
cat > "$R/usr/share/applications/$APP_ID.desktop" <<DESKTOP
[Desktop Entry]
Type=Application
Name=$APP_NAME
Comment=Your devices' files, on all your devices
Exec=$N-desktop %u
Icon=$APP_ID
Terminal=false
Categories=Network;FileTransfer;
MimeType=x-scheme-handler/$N;
StartupWMClass=$N
DESKTOP
cat > "$R/DEBIAN/control" <<CONTROL
Package: $N
Version: $V
Architecture: $A
Maintainer: $APP_NAME <support@${N}.invalid>
Depends: libgtk-4-1, libwebkitgtk-6.0-4, xdg-utils
Recommends: fuse3
Section: net
Priority: optional
Description: Your devices' files, on all your devices
 Shares folders between your own computers, NAS and phone, straight from
 device to device. Nothing is uploaded to a cloud.
CONTROL
dpkg-deb --root-owner-group --build "$R" "$D/${N}_${V}_$A.deb"
