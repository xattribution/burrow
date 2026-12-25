#!/bin/sh
# The drive's tests, which write a line for everything the system asks. Prints how each one
# ended, and all of what those wrote that failed: the end of the log alone hid their names.
O=$(mktemp)
go test -v -timeout 15m ./internal/drive/... > "$O" 2>&1
code=$?
grep -E '^ *--- |^(ok|FAIL|panic)' "$O"
grep -oE '^--- FAIL: [A-Za-z0-9_]+' "$O" | sed 's/.*: //' | while read -r t; do
  echo; echo "== $t"
  awk -v t="$t" '/^=== (RUN|CONT|NAME) /{on=($3==t || index($3,t"/")==1)} on; $0 ~ "^--- FAIL: "t" "{on=1} /^--- (PASS|FAIL|SKIP)/ && $0 !~ t{on=0}' "$O" | cut -c1-300 | tail -250
done
grep -q '^panic' "$O" && grep -A60 '^panic' "$O"
rm -f "$O"
exit $code
