#!/bin/sh
# Runs the root package's tests in parallel shards: each test starts its own server
# and folders, so they don't depend on each other. Extra arguments go to every shard.
set -e
N=${SHARDS:-4}
D=$(mktemp -d)
trap 'rm -rf "$D"' EXIT
go test -c ${RACE:+-race} -o "$D/t" .
"$D/t" -test.list '.*' | grep '^Test' | grep -E "${ONLY:-.}" | grep -v "${SKIP:-^$}" > "$D/all"
pids=
i=0
while [ $i -lt "$N" ]; do
  pat=$(awk -v n="$N" -v i="$i" 'NR % n == i' "$D/all" | paste -sd'|' -)
  ("$D/t" -test.run "^($pat)\$" -test.timeout 5m "$@" > "$D/$i.log" 2>&1) &
  pids="$pids $!"
  i=$((i + 1))
done
fail=0
i=0
for p in $pids; do
  wait "$p" || { fail=1; grep -E -A2 '^ *--- FAIL|^panic:' "$D/$i.log" | head -60; grep -v '^20[0-9][0-9]/' "$D/$i.log" | tail -60; }
  i=$((i + 1))
done
[ $fail = 0 ] && echo "ok: $(wc -l < "$D/all") tests in $N shards"
exit $fail
