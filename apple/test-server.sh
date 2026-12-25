#!/bin/sh
# A server in the shape it has in its one container, on this Mac, with a few folders and the
# person mara, and with "both" another device on her account, called Studio. For the tests and for the simulator.
#   apple/test-server.sh start|both|stop       its place is $NS_DIR, or build/server
# The app takes its certificate when SSL_CERT_FILE names $NS_DIR/cert.pem; a simulator with
#   xcrun simctl keychain booted add-root-cert build/server/cert.pem
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
D=${NS_DIR:-$HERE/build/server}
[ ! -f "$D/pid" ] || kill $(cat "$D/pid") 2>/dev/null || true
[ "${1:-start}" != stop ] || { rm -f "$D/pid"; exit 0; }
rm -rf "$D"
mkdir -p "$D/data/Photos/Canada 2026" "$D/data/Documents" "$D/data/Family" "$D/drop" "$D/state"
printf '%s' iVBORw0KGgoAAAANSUhEUgAAAEAAAAAwCAIAAAAuKetIAAAATklEQVR42u3RQQ0AIAwAsQ1JvFGCJuTwRhsyyELPQXM514nKtSgeAAAAAAAAAAAAAAAAwKtyj+4AAAAAAAAAAAAAAAAAAAAAAAAAwG+ACyBkAyVDnQoYAAAAAElFTkSuQmCC | base64 -d > "$D/data/Photos/Red boat.png"
[ ! -d "$HERE/build/pictures" ] || cp "$HERE/build/pictures/"* "$D/data/Photos/Canada 2026/"
printf 'Day 1  To the lake\nDay 2  Back\n' > "$D/data/Photos/Canada 2026/Route.txt"
printf 'income 12, rent 9\n' > "$D/data/Documents/Budget 2027.txt"
printf 'candles\n' > "$D/data/Family/List.txt"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -pkeyopt ec_param_enc:named_curve -nodes -days 30 -subj /CN=localhost \
  -addext subjectAltName=DNS:localhost,IP:127.0.0.1 -addext extendedKeyUsage=serverAuth \
  -keyout "$D/key.pem" -out "$D/cert.pem" 2>/dev/null
(cd "$HERE/.." && go build -o "$HERE/build/burrow" .)
BURROW_ADDR=127.0.0.1:48823 BURROW_PUBLIC_ADDR=127.0.0.1:48824 BURROW_DATA="$D/data" BURROW_DROP="$D/drop" BURROW_STATE="$D/state" \
  BURROW_TLS_CERT="$D/cert.pem" BURROW_TLS_KEY="$D/key.pem" BURROW_SERVE_CONNECT=https://localhost:48824 BURROW_NAME=Atlas \
  BURROW_CONNECT_STUN_ADDR=127.0.0.1:0 nohup "$HERE/build/burrow" > "$D/log" 2>&1 &
echo $! > "$D/pid"
for i in 1 2 3 4 5 6 7 8 9 10; do
  curl -sfk https://127.0.0.1:48823/healthz > /dev/null && break
  sleep 1
done
curl -sSfk https://127.0.0.1:48823/api/setup -H 'X-Burrow: 1' -H 'Content-Type: application/json' \
  -d '{"user":"mara","password":"correct horse battery","public_url":"","roots":["Photos","Documents","Family"],"key":""}'
echo
[ "${1:-start}" = both ] || exit 0
mkdir -p "$D/data2/Drawings" "$D/drop2" "$D/state2"
printf 'a house with a red roof\n' > "$D/data2/Drawings/Red roof.txt"
S=https://localhost:48824
curl -sSfk -c "$D/cookies" $S/api/login -H "Origin: $S" -H 'X-Burrow: 1' -H 'Content-Type: application/json' -d '{"user":"mara","password":"correct horse battery"}' > /dev/null
CODE=$(curl -sSfk -b "$D/cookies" $S/api/app/invites -H "Origin: $S" -H 'X-Burrow: 1' -H 'Content-Type: application/json' -d '{"hours":1}' | sed 's/.*"code":"\([^"]*\)".*/\1/')
GODEBUG=x509sslcertoverrideplatform=1 SSL_CERT_FILE="$D/cert.pem" BURROW_ADDR=127.0.0.1:48825 BURROW_PUBLIC_ADDR=127.0.0.1:48826 BURROW_DATA="$D/data2" BURROW_DROP="$D/drop2" \
  BURROW_STATE="$D/state2" BURROW_JOIN="$CODE" BURROW_NAME=Studio nohup "$HERE/build/burrow" > "$D/log2" 2>&1 &
echo $! >> "$D/pid"
