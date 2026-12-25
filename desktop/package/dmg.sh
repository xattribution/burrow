#!/bin/sh
# dmg.sh NAME FOLDER FILE: a disk image of a folder. macOS sometimes says "Resource busy",
# because something still looks at the files that were just made, and a moment later it works.
for i in 1 2 3 4 5; do
  rm -f "$3"
  if E=$(hdiutil create -volname "$1" -srcfolder "$2" -format UDZO "$3" 2>&1); then exit 0; fi
  echo "$E" >&2
  sleep $((i * 5))
done
exit 1
