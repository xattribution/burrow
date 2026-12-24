#!/bin/sh
# Makes burrow_<version>_<arch>.deb from dist/linux (burrow-desktop, burrow-node,
# maybe burrow-tether).
#   desktop/package/linux.sh 1.0.0 dist/linux [amd64|arm64]
set -eu
V=$1
D=$2
A=${3:-$(dpkg --print-architecture)}
HERE=$(cd "$(dirname "$0")" && pwd)
R=$(mktemp -d)
trap 'rm -rf "$R"' EXIT
chmod 755 "$R"
install -Dm755 "$D/burrow-desktop" "$R/usr/lib/burrow/burrow-desktop"
install -Dm755 "$D/burrow-node" "$R/usr/lib/burrow/burrow-node"
[ ! -f "$D/burrow-tether" ] || install -Dm755 "$D/burrow-tether" "$R/usr/lib/burrow/burrow-tether"
install -Dm644 "$HERE/../build/icon.svg" "$R/usr/share/icons/hicolor/scalable/apps/app.burrow.desktop.svg"
mkdir -p "$R/usr/bin" "$R/usr/share/applications" "$R/DEBIAN"
ln -s ../lib/burrow/burrow-desktop "$R/usr/bin/burrow-desktop"
cat > "$R/usr/share/applications/app.burrow.desktop.desktop" <<DESKTOP
[Desktop Entry]
Type=Application
Name=Burrow
Comment=Your devices' files, on all your devices
Exec=burrow-desktop %u
Icon=app.burrow.desktop
Terminal=false
Categories=Network;FileTransfer;
MimeType=x-scheme-handler/burrow;
StartupWMClass=burrow
DESKTOP
cat > "$R/DEBIAN/control" <<CONTROL
Package: burrow
Version: $V
Architecture: $A
Maintainer: Burrow <support@burrow.invalid>
Depends: libgtk-4-1, libwebkitgtk-6.0-4, xdg-utils
Recommends: fuse3
Section: net
Priority: optional
Description: Your devices' files, on all your devices
 Shares folders between your own computers, NAS and phone, straight from
 device to device. Nothing is uploaded to a cloud.
CONTROL
dpkg-deb --root-owner-group --build "$R" "$D/burrow_${V}_$A.deb"
