#!/bin/sh
# dmg.sh NAME FOLDER FILE: a disk image of a folder. Its size is given, since macOS can guess
# it too small and then runs out of room inside; what stays free is packed to nothing. It
# also says "Resource busy" at times, because something still looks at new files.
M=$(find "$2" -type f -exec stat -f %z {} + | awk '{ s += $1 } END { print int(s / 1048576 * 1.1) + 30 }')
for i in 1 2 3; do
  rm -f "$3"
  if E=$(hdiutil create -volname "$1" -srcfolder "$2" -size "${M}m" -format UDZO "$3" 2>&1); then exit 0; fi
  echo "$E" >&2
  df -m "$2" >&2
  sleep $((i * 5))
done
exit 1
