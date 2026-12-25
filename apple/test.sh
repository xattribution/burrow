#!/bin/sh
# The tests of NetsplineKit on this Mac, with a real server and the real program both within
# the test and next to it. Run build-go.sh first.
#   apple/test.sh [filter]
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
export NS_DIR="$HERE/build/test-server"
"$HERE/test-server.sh" start
trap '"$HERE/test-server.sh" stop' EXIT
export GODEBUG=x509sslcertoverrideplatform=1 SSL_CERT_FILE="$NS_DIR/cert.pem" NETSPLINE_SERVER=https://localhost:48824 NETSPLINE_PASSWORD="correct horse battery" NETSPLINE_NODE="$HERE/build/burrow"
swift test --package-path "$HERE/NetsplineKit" ${1:+--filter "$1"}
