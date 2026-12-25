#!/bin/sh
# A Mac that signs in to the server of test-server.sh and waits to be let in, for looking at
# that. It waits until this script is ended. For tour.sh and mac-tour.sh.
set -eu
B=$(cd "$(dirname "$0")" && pwd)/build
H="$B/knock" S=https://localhost:48824
rm -rf "$H"; mkdir -p "$H/Library"; mkfifo "$H/in"
HOME="$H" CFFIXED_USER_HOME="$H" GODEBUG=x509sslcertoverrideplatform=1 SSL_CERT_FILE="$B/server/cert.pem" "$B/burrow" app --shell < "$H/in" > "$H/out" 2> "$H/log" &
exec 3> "$H/in" # it ends when this does
trap 'exec 3>&-; exit 0' TERM INT
for i in 1 2 3 4 5 6 7 8 9 10; do grep -q '"url"' "$H/out" && break; sleep 0.5; done
U=$(sed 's/.*"url":"\([^"]*\)".*/\1/' "$H/out" | head -1) A=$(sed 's/.*"url":"\(http:\/\/[^/"]*\).*/\1/' "$H/out" | head -1)
curl -sf -c "$H/app" "$U" > /dev/null
app() { curl -sSf -b "$H/app" -X "$1" "$A$2" -H "Origin: $A" -H 'X-Burrow: 1' -H 'Content-Type: application/json' ${3:+-d "$3"}; }
web() { curl -sSk -b "$B/server/cookies" -c "$B/server/cookies" -H "Origin: $S" -H 'X-Burrow: 1' "$@"; }
for J in $(web $S/api/app/state | python3 -c 'import json,sys; print(*[j["id"] for j in json.load(sys.stdin)["joins"]])'); do web -X DELETE "$S/api/app/joins/$J" > /dev/null; done
app PUT /api/app/server "{\"address\":\"$S\"}" > /dev/null
P=$(app POST /api/app/signin '{"provider":"password"}' | python3 -c 'import json,sys; print(json.load(sys.stdin)["url"].replace("add=1&", ""))') # as an earlier version of the app does, which has to be approved
web -L "$P" > "$H/page"
python3 - "$H/page" > "$H/form" << 'P'
import html, re, sys, urllib.parse
p = open(sys.argv[1]).read()
print(html.unescape(re.search(r'action="([^"]*)"', p).group(1)))
print(urllib.parse.urlencode(re.findall(r'<input type="hidden" name="([^"]*)" value="([^"]*)"', p)))
P
T=$(head -1 "$H/form"); case $T in http*) ;; *) T="$S$T" ;; esac
web -L "$T" --data "$(tail -1 "$H/form")" > /dev/null
echo waits
while :; do # its digits, for whoever types them, and yes when that was done
  app GET /api/app/state | python3 -c 'import json,sys; a=json.load(sys.stdin)["approve"]; open(sys.argv[1],"w").write(a["code"]); sys.exit(a["ask"]!="confirm")' "$B/digits" && app POST /api/app/approval '{"answer":"yes"}' > /dev/null
  sleep 1
done
