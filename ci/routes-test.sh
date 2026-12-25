#!/bin/sh
# Two devices, a server, a home network, a VPN and the internet, in network namespaces.
# Which way files take, and how long they stand still when a network comes or goes.
# Needs root, iproute2 and /dev/net/tun. Takes about twenty minutes.
#   sh ci/routes-test.sh [scenario]
# With BURROW_TEST_TOLD=1 the devices hear of another network from the system, as on a Mac or an
# iPhone, instead of looking every two seconds.
set -e
cd "$(dirname "$0")/.."
BURROW_TEST_NETNS=1 go test -count=1 -v -timeout 30m -run "^TestRoutes\$${1:+/$1}" .
