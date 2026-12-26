#!/bin/bash
# Sets up GitHub Actions runners for xattribution/netspline in a WSL Ubuntu on Windows.
# Run once, from PowerShell (docs/CI.md has the commands). Safe to run again: it skips
# what is already there and re-registers the runners. The registration token comes from
# the GitHub CLI signed in on Windows, handed to WSL in RUNNER_TOKEN.
set -euo pipefail
U=ghrunner
H=/home/$U
N=3 # runners, so the Go tests, the app tests and the emulator tests run side by side
GH="/mnt/c/Program Files/GitHub CLI/gh.exe"
REPO=xattribution/netspline
log() { printf '\n== %s\n' "$*"; }
trap 'echo "FAILED at line $LINENO: $BASH_COMMAND"' ERR

log "Packages (Docker, Samba for the SMB tests, build tools)"
export DEBIAN_FRONTEND=noninteractive
apt-get update -q
apt-get install -y -q docker.io docker-buildx qemu-user-static binfmt-support samba git gh curl unzip zip jq \
  build-essential pkg-config libssl-dev ca-certificates > /dev/null
systemctl enable --now docker > /dev/null

log "Runner user $U: its own home, Docker and KVM, sudo without a password for the CI steps that need it"
id "$U" > /dev/null 2>&1 || useradd -m -s /bin/bash "$U"
usermod -aG docker,kvm "$U"
echo "$U ALL=(ALL) NOPASSWD:ALL" > /etc/sudoers.d/ghrunner
chmod 440 /etc/sudoers.d/ghrunner

log "Android SDK, NDK and emulator in $H/android-sdk"
sudo -u "$U" -H bash -s <<'SDK'
set -euo pipefail
S=$HOME/android-sdk
if [ ! -x "$S/cmdline-tools/latest/bin/sdkmanager" ]; then
  mkdir -p "$S/cmdline-tools" && cd "$(mktemp -d)"
  Z=$(curl -s https://dl.google.com/android/repository/repository2-3.xml | grep -oE 'commandlinetools-linux-[0-9]+_latest\.zip' | sort -V | tail -1)
  curl -sfLO "https://dl.google.com/android/repository/$Z" && unzip -q "$Z" && rm -rf "$S/cmdline-tools/latest" && mv cmdline-tools "$S/cmdline-tools/latest"
fi
M="$S/cmdline-tools/latest/bin/sdkmanager"
yes | "$M" --licenses > /dev/null || true
# the newest stable NDK, from Google's package list (sdkmanager --list changed its format)
NDK=$(curl -s https://dl.google.com/android/repository/repository2-3.xml | python3 -c '
import re, sys
s = sys.stdin.read()
st = [p for p, b in re.findall(r"<remotePackage path=\"(ndk;[0-9.]+)\"(.*?)</remotePackage>", s, re.S) if "channel-0" in b]
print(max(st, key=lambda p: [int(x) for x in p.split(";")[1].split(".")]))')
# installed here rather than by the jobs: Gradle and the emulator action would each
# download them, and two runners doing that at once into this one SDK corrupt it
"$M" "platform-tools" "platforms;android-37.2" "build-tools;37.0.0" "build-tools;36.0.0" "emulator" \
  "system-images;android-34;google_apis;x86_64" "$NDK" > /dev/null
ln -sfn "$S/ndk/${NDK#ndk;}" "$S/ndk-latest"
echo "SDK ready, $NDK"
SDK

log "Rust for $U"
sudo -u "$U" -H bash -c 'command -v ~/.cargo/bin/rustup > /dev/null || curl -sSf https://sh.rustup.rs | sh -s -- -y -q --profile minimal > /dev/null; ~/.cargo/bin/rustup show active-toolchain'

log "Runners"
V=$(curl -s https://api.github.com/repos/actions/runner/releases/latest | jq -r .tag_name | sed 's/^v//')
PKG=$H/runner-pkg/actions-runner-linux-x64-$V.tar.gz
if [ ! -f "$PKG" ]; then
  sudo -u "$U" mkdir -p "$H/runner-pkg"
  sudo -u "$U" curl -sfL -o "$PKG" "https://github.com/actions/runner/releases/download/v$V/actions-runner-linux-x64-$V.tar.gz"
fi
# from RUNNER_TOKEN (gh on Windows, passed in through WSLENV), or gh.exe directly when that can see the Windows sign-in
TOKEN=${RUNNER_TOKEN:-$("$GH" api -X POST "repos/$REPO/actions/runners/registration-token" --jq .token < /dev/null | tr -d '\r' || true)}
[ -n "$TOKEN" ] || { echo "Could not get a runner registration token from GitHub (is gh signed in on Windows?)"; exit 1; }
for i in $(seq 1 $N); do
  R=$H/runner-$i
  if [ -f "$R/.runner" ]; then
    (cd "$R" && ./svc.sh stop > /dev/null 2>&1 || true; ./svc.sh uninstall > /dev/null 2>&1 || true)
    rm -f "$R/.runner" "$R"/.credentials*
  fi
  sudo -u "$U" mkdir -p "$R"
  sudo -u "$U" tar -xzf "$PKG" -C "$R"
  L=burrow
  [ "$i" = 1 ] && L=burrow,emulator # one emulator at a time: they share ports
  cat > "$R/.env" <<ENV
ANDROID_HOME=$H/android-sdk
ANDROID_SDK_ROOT=$H/android-sdk
ANDROID_NDK_HOME=$H/android-sdk/ndk-latest
ANDROID_NDK_LATEST_HOME=$H/android-sdk/ndk-latest
BURROW_SMB_DIR=/tmp/burrow-smb-$i
BURROW_SMB_PORT=4454$i
PATH=$H/.cargo/bin:$H/android-sdk/platform-tools:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
ENV
  chown "$U:$U" "$R/.env"
  sudo -u "$U" bash -c "cd '$R' && ./config.sh --unattended --replace --url https://github.com/$REPO --token '$TOKEN' --name kdesktop-$i --labels $L --work _work" > /dev/null
  (cd "$R" && ./svc.sh install "$U" > /dev/null && ./svc.sh start > /dev/null)
  echo "kdesktop-$i registered ($L) and running"
done
log "Done"
