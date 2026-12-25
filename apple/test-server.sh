#!/bin/sh
# A server in the shape it has in its one container, on this Mac, with a few folders and the
# person mara, a mail server that keeps what it gets in mail/, and with "both" another device on her account, called Studio. For the tests and for the simulator.
#   apple/test-server.sh start|both|scene|stop       its place is $NS_DIR, or build/server
# "scene" is both, with links, visits, favorites, something deleted and two AIs, to look at.
# The app takes its certificate when SSL_CERT_FILE names $NS_DIR/cert.pem; a simulator with
#   xcrun simctl keychain booted add-root-cert build/server/cert.pem
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
D=${NS_DIR:-$HERE/build/server}
[ ! -f "$D/pid" ] || kill $(cat "$D/pid") 2>/dev/null || true
[ "${1:-start}" != stop ] || { rm -f "$D/pid"; exit 0; }
rm -rf "$D"
ROOTS='"Photos","Documents","Family"'
[ "${1:-start}" != scene ] || { ROOTS="$ROOTS"',"Films","Music"'; mkdir -p "$D/data/Films" "$D/data/Music"; }
mkdir -p "$D/data/Photos/Canada 2026" "$D/data/Documents" "$D/data/Family" "$D/drop" "$D/state"
printf '%s' iVBORw0KGgoAAAANSUhEUgAAAEAAAAAwCAIAAAAuKetIAAAATklEQVR42u3RQQ0AIAwAsQ1JvFGCJuTwRhsyyELPQXM514nKtSgeAAAAAAAAAAAAAAAAwKtyj+4AAAAAAAAAAAAAAAAAAAAAAAAAwG+ACyBkAyVDnQoYAAAAAElFTkSuQmCC | base64 -d > "$D/data/Photos/Red boat.png"
PICS="$HERE/build/pictures"
if [ ! -d "$PICS" ]; then # some of the system's own
  mkdir -p "$PICS"
  for N in "Mac Blue" "Mac Pink" "iMac Blue" "iMac Orange" "iMac Pink" "iMac Green"; do
    sips -s format jpeg --resampleWidth 1600 "/System/Library/Desktop Pictures/.thumbnails/$N.heic" --out "$PICS/$N.jpg" > /dev/null
  done
fi
cp "$PICS/"* "$D/data/Photos/Canada 2026/"
printf 'Day 1  To the lake\nDay 2  Back\n' > "$D/data/Photos/Canada 2026/Route.txt"
printf 'income 12, rent 9\n' > "$D/data/Documents/Budget 2027.txt"
printf 'candles\n' > "$D/data/Family/List.txt"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -pkeyopt ec_param_enc:named_curve -nodes -days 30 -subj /CN=localhost \
  -addext subjectAltName=DNS:localhost,IP:127.0.0.1 -addext extendedKeyUsage=serverAuth \
  -keyout "$D/key.pem" -out "$D/cert.pem" 2>/dev/null
(cd "$HERE/.." && go build -o "$HERE/build/burrow" .)
BURROW_ADDR=127.0.0.1:48823 BURROW_PUBLIC_ADDR=127.0.0.1:48824 BURROW_DATA="$D/data" BURROW_DROP="$D/drop" BURROW_STATE="$D/state" \
  BURROW_TLS_CERT="$D/cert.pem" BURROW_TLS_KEY="$D/key.pem" BURROW_SERVE_CONNECT=https://localhost:48824 BURROW_NAME=Atlas \
  BURROW_LAN_URL=https://127.0.0.1:48823 BURROW_CONNECT_GOOGLE_CLIENT_ID=nobody BURROW_CONNECT_GOOGLE_CLIENT_SECRET=nothing BURROW_CONNECT_STUN_ADDR=127.0.0.1:0 nohup "$HERE/build/burrow" > "$D/log" 2>&1 &
echo $! > "$D/pid"
for i in 1 2 3 4 5 6 7 8 9 10; do
  curl -sfk https://127.0.0.1:48823/healthz > /dev/null && break
  sleep 1
done
curl -sSfk https://127.0.0.1:48823/api/setup -H 'X-Burrow: 1' -H 'Content-Type: application/json' \
  -d '{"user":"mara","password":"correct horse battery","public_url":"","roots":['"$ROOTS"'],"key":""}'
echo
S=https://localhost:48824
api() { curl -sSk -b "$D/cookies" -X "$1" "$S$2" -H "Origin: $S" -H 'X-Burrow: 1' -H 'Content-Type: application/json' ${3:+-d "$3"}; }
curl -sSfk -c "$D/cookies" $S/api/login -H "Origin: $S" -H 'X-Burrow: 1' -H 'Content-Type: application/json' -d '{"user":"mara","password":"correct horse battery"}' > /dev/null
nohup python3 "$HERE/mail.py" 48827 "$D/mail" > "$D/mail-log" 2>&1 & echo $! >> "$D/pid"
sleep 1
api PUT /api/mail '{"host":"127.0.0.1","port":48827,"security":"none","from":"atlas@example.com"}' > /dev/null
[ "${1:-start}" != start ] || exit 0
mkdir -p "$D/data2/Drawings" "$D/drop2" "$D/state2"
printf 'a house with a red roof\n' > "$D/data2/Drawings/Red roof.txt"
CODE=$(curl -sSfk -b "$D/cookies" $S/api/app/invites -H "Origin: $S" -H 'X-Burrow: 1' -H 'Content-Type: application/json' -d '{"hours":1}' | sed 's/.*"code":"\([^"]*\)".*/\1/')
GODEBUG=x509sslcertoverrideplatform=1 SSL_CERT_FILE="$D/cert.pem" BURROW_ADDR=127.0.0.1:48825 BURROW_PUBLIC_ADDR=127.0.0.1:48826 BURROW_DATA="$D/data2" BURROW_DROP="$D/drop2" \
  BURROW_STATE="$D/state2" BURROW_JOIN="$CODE" BURROW_NAME=Studio nohup "$HERE/build/burrow" > "$D/log2" 2>&1 &
echo $! >> "$D/pid"
[ "$1" = scene ] || exit 0

field() { sed "s/.*\"$1\":\"\([^\"]*\)\".*/\1/"; }
P="$D/data"
mkdir -p "$P/Photos/Winter 2025" "$P/Family/Christmas" "$P/Documents/Insurance" "$D/data2/Video editing"
printf 'PK' > "$P/Documents/A very long name for a contract that nobody ever shortened, second version, signed.pdf"
printf 'x' > "$P/Documents/Kitchen plan v3.pdf"; printf 'x' > "$P/Documents/Old list.txt"; printf 'x' > "$P/Documents/Insurance/Household policy.pdf"
say -o "$P/Music/Speech.m4a" --file-format=m4af 'Merry Christmas to all of you' 2>/dev/null || true
FILM=$(find /System/Library -name '*.mov' -size +300k -size -9000k 2>/dev/null | head -1)
[ -z "$FILM" ] || cp "$FILM" "$P/Films/By the lake.mov"
python3 "$HERE/many.py" "$P" "$PICS"
api POST /api/rescan > /dev/null; sleep 8
cp "$P/Photos/Canada 2026/"*.jpg "$P/Photos/Winter 2025/" 2>/dev/null || true # these are the latest
api POST /api/rescan > /dev/null; sleep 4
api POST /api/favorites '{"path":"Photos/Canada 2026"}' > /dev/null
api POST /api/favorites '{"path":"Documents/Kitchen plan v3.pdf"}' > /dev/null
L=$(api POST /api/shares '{"path":"Photos/Canada 2026","mode":"link","expires_hours":168}' | field id)
api POST /api/shares '{"path":"Documents/Insurance/Household policy.pdf","mode":"link","people":["mom@gmail.com","sam.okafor@example.com"]}' > /dev/null
api POST /api/shares '{"path":"Documents/Kitchen plan v3.pdf","mode":"link","expires_hours":-1,"password":"red boat"}' > /dev/null
api POST /api/shares '{"path":"Family/Christmas","mode":"receive","label":"Photos from Mom","sort":"day","expires_hours":-1}' > /dev/null
O=$(api POST /api/shares '{"path":"Documents/Budget 2027.txt","mode":"link"}' | field id)
api PATCH "/api/shares/$O" '{"revoked":true}' > /dev/null
curl -sk "$S/s/$L" > /dev/null; curl -sk "$S/s/$L/zip" > /dev/null
api POST /api/fs/delete '{"paths":["Documents/Old list.txt"]}' > /dev/null
N=$(date +%s)
printf '# The render\n' > "$D/state/aishare/00000000000000000000000000000001"; printf 'x' > "$D/state/aishare/00000000000000000000000000000002" # without them the share ends
sqlite3 "$D/state/burrow.db" ".timeout 5000" "
INSERT INTO ai_agents(id,user_id,name,state,client,created,last_used) SELECT 'a1',id,'Claude Code on Studio','on','',$N,$N FROM users LIMIT 1;
INSERT INTO ai_agents(id,user_id,name,state,client,created,last_used) SELECT 'a2',id,'ChatGPT','on','',$N,$N FROM users LIMIT 1;
INSERT INTO ai_shares(id,user_id,from_agent,from_name,title,note,created,ready,ends,once,ask_at,ask_hours,ask_by,ask_why) SELECT 'h1',id,'a1','Claude Code on Studio','Kitchen render, all angles','The window side has the new worktop. Compare the two.',$N,$N,$N+20000,1,$N,5,'a2','Still rendering the second angle' FROM users LIMIT 1;
INSERT INTO ai_share_to(share_id,agent_id) VALUES('h1','a2');
INSERT INTO ai_files(id,share_id,n,name,size,off,sha256,updated) VALUES('00000000000000000000000000000001','h1',1,'notes.md',1600,1600,'x',$N),('00000000000000000000000000000002','h1',2,'worktop.png',482000,482000,'x',$N);"
