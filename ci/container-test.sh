#!/bin/sh
# The container as people run it: deploy/truenas-app.yaml with paths of this machine and its
# two lines for a proxy and for Connect turned on, and an nginx with a certificate and the
# lines from the README in front. container_test.go sets it up in a browser, signs a node in
# and reads a file each way. IMAGE names a finished image; without it, one is built.
set -e
cd "$(dirname "$0")/.."
D=$(mktemp -d)
NAME=ghcr.io/xattribution/netspline:latest
app="docker compose -p burrow-test -f $D/app.yaml -f $D/proxy.yaml"
end() {
  code=$?
  [ $code = 0 ] || $app logs --no-color 2>&1 | tail -80
  $app down -v > /dev/null 2>&1 || true
  rm -rf "$D"
  exit $code
}
trap end EXIT
trap 'exit 130' INT TERM

if [ -n "$IMAGE" ]; then
  docker tag "$IMAGE" "$NAME"
else
  # the bridge for phones takes a Rust toolchain and isn't tried here, so it is left out
  mkdir "$D/tether" && printf '#!/bin/sh\nexit 1\n' > "$D/tether/burrow-tether" && chmod +x "$D/tether/burrow-tether"
  docker build -q --build-context tether="$D/tether" -t "$NAME" .
fi

mkdir -p "$D/files/Drop" "$D/files/Music" "$D/state" "$D/proxy"
echo 'la la' > "$D/files/Music/song.txt"
sed -e "s|/mnt/pool/files/Drop:|$D/files/Drop:|" -e "s|/mnt/pool/files:|$D/files:|" -e "s|/mnt/pool/apps/burrow/state:|$D/state:|" -e "s|\"1000:1000\"|\"$(id -u):$(id -g)\"|" \
  -e 's|# \(BURROW_TRUSTED_PROXIES: \)[0-9.]*|\1172.31.77.5|' -e 's|# \(BURROW_SERVE_CONNECT: \)[^ ]*|\1https://nas.test|' deploy/truenas-app.yaml > "$D/app.yaml"
for want in "$D/files:/data" "$D/files/Drop:/drop" "$D/state:/state" '^      BURROW_TRUSTED_PROXIES: 172.31.77.5' '^      BURROW_SERVE_CONNECT: https://nas.test'; do
  grep -q "$want" "$D/app.yaml" || { echo "deploy/truenas-app.yaml has changed; $0 no longer finds $want"; exit 1; }
done

openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 2 -subj /CN=proxy -addext subjectAltName=DNS:nas.test,DNS:share.test -keyout "$D/proxy/key.pem" -out "$D/proxy/crt.pem" 2> /dev/null
chmod 644 "$D/proxy/key.pem"
cat > "$D/proxy.yaml" <<EOF
services:
  burrow:
    networks: { default: { ipv4_address: 172.31.77.4 } }
  proxy:
    image: nginx:1.28-alpine
    ports: ["127.0.0.1:47843:443"]
    volumes: ["$D/proxy:/proxy:ro", "$D/state/tls/burrow.crt:/data/burrow.crt:ro", "$D/proxy/site.conf:/etc/nginx/conf.d/default.conf:ro"]
    networks: { default: { ipv4_address: 172.31.77.5 } }
networks:
  default: { ipam: { config: [{ subnet: 172.31.77.0/24 }] } }
EOF
# what Nginx Proxy Manager makes of a proxy host with Websockets Support, and the Advanced lines
awk '/^   client_max_body_size/, /^   ```/' README.md | grep -v '```' > "$D/advanced"
[ "$(wc -l < "$D/advanced")" -ge 8 ] || { echo "the Advanced lines aren't in the README where $0 looks for them"; exit 1; }
cat > "$D/proxy/site.conf" <<EOF
server {
  listen 443 ssl;
  http2 on;
  server_name nas.test share.test;
  ssl_certificate /proxy/crt.pem;
  ssl_certificate_key /proxy/key.pem;
$(cat "$D/advanced")
  location / {
    proxy_set_header Host \$host;
    proxy_set_header X-Forwarded-Proto \$scheme;
    proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
    proxy_set_header Upgrade \$http_upgrade;
    proxy_set_header Connection \$http_connection;
    proxy_http_version 1.1;
    proxy_pass https://burrow:47824;
  }
}
EOF

$app up -d --wait --wait-timeout 90 burrow # the image's own health check
$app up -d proxy
KEY=$($app logs --no-color burrow | sed -n 's/.*Setup key: \([^ ]*\).*/\1/p' | tail -1)
[ -n "$KEY" ] || { echo "no setup key in the log"; exit 1; }
BURROW_TEST_CONTAINER="$KEY" BURROW_TEST_CA="$D/proxy/crt.pem" go test -count=1 -timeout 5m -run '^TestContainer$' "$@" .
$app logs --no-color burrow | grep -F 'connect: serving https://nas.test'
