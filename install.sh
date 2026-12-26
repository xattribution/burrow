#!/usr/bin/env bash
# Installs Netspline on a computer or NAS with Docker.
#   curl -fsSL https://raw.githubusercontent.com/xattribution/netspline/main/install.sh \
#     | sudo bash -s -- install /path/to/your/files
# Commands: install <folder> | address <https://...> | update [version] | backup | restore <file> | status | uninstall
set -euo pipefail

REPO_RAW="${BURROW_REPO_RAW:-https://raw.githubusercontent.com/xattribution/netspline/main}"
OWNER="${SUDO_USER:-$(id -un)}"
HOME_DIR="$(getent passwd "$OWNER" 2>/dev/null | cut -d: -f6 || true)"
[ -n "$HOME_DIR" ] || HOME_DIR=$(eval echo "~$OWNER")
DIR="$HOME_DIR/netspline"
[ ! -d /mnt/user/appdata ] || DIR=/mnt/user/appdata/netspline   # Unraid: the home folder is gone after a restart
[ ! -f "$HOME_DIR/burrow/.env" ] || DIR="$HOME_DIR/burrow"      # an older install
DIR="${BURROW_DIR:-$DIR}"
cmd="${1:-help}"

need_root() { [ "$(id -u)" -eq 0 ] || { echo "Please run this with sudo."; exit 1; }; }
compose() { (cd "$DIR" && docker compose "$@"); }
# An older install calls its service and container burrow, and so does a compose.override.yaml
# written for it. It keeps that name.
NAME=netspline
[ ! -f "$DIR/.env" ] || grep -q '^  netspline:' "$DIR/compose.yaml" 2>/dev/null || NAME=burrow
fetch_compose() { # fetch_compose FILE
  curl -fsSL "$REPO_RAW/deploy/compose.yaml" -o "$1"
  [ "$NAME" = netspline ] || sed -i.tmp -e "s/^  netspline:/  $NAME:/" -e "s/container_name: netspline/container_name: $NAME/" "$1"
  rm -f "$1.tmp"
}
# Every compose.yaml this script handed out before it started keeping .compose.upstream.yaml,
# so an untouched copy from an older install still counts as untouched.
SHIPPED_COMPOSE="8d3e321d9bd3f889e8d3fc1de61469b0cdf0faf465b39faf9f214b0ee8fd4f5c 2c3f8197fe1cd0891d535b920f89ac47a08160fc21a920a911b698f93316fe95 60cb89a466d2d262d15c735bdf452a54eb9b4d2bca33a1bb5432d998e7f32612"
untouched() {
  [ -f "$DIR/.compose.upstream.yaml" ] && cmp -s "$1" "$DIR/.compose.upstream.yaml" && return 0
  case " $SHIPPED_COMPOSE " in *" $(sha256sum "$1" | cut -d' ' -f1) "*) return 0 ;; esac
  return 1
}
running() { [ -n "$(docker ps -q -f name="^$NAME\$")" ]; }
backup_to() {
  docker exec "$NAME" burrow backup "/state/$1" && mkdir -p "$DIR/backups" && mv "$DIR/state/$1" "$DIR/backups/$1" || return 1
  c="${1%.db}.connect.db"   # the devices' accounts, with an address
  [ ! -f "$DIR/state/$c" ] || mv "$DIR/state/$c" "$DIR/backups/$c"
}
# set_env KEY VALUE writes KEY=VALUE into .env, or removes KEY when VALUE is empty
set_env() {
  grep -v "^$1=" "$DIR/.env" > "$DIR/.env.tmp" || true
  [ -n "$2" ] && echo "$1=$2" >> "$DIR/.env.tmp"
  mv "$DIR/.env.tmp" "$DIR/.env"
}
# copy_db FROM TO copies a database with its log, which can hold the last changes
copy_db() {
  rm -f "$2-wal" "$2-shm"
  cp "$1" "$2" || return 1
  if [ -f "$1-wal" ]; then cp "$1-wal" "$2-wal" || return 1; fi
}
# image_tag turns a running version (main-<commit> or v1.2.3-<commit>) into the image tag that holds it
image_tag() { c=$(printf '%s' "$1" | grep -oE '[0-9a-f]{40}$' || true); [ -n "$c" ] && echo "sha-${c:0:7}" || echo ""; }

wait_healthy() {
  for _ in $(seq 1 30); do docker exec "$NAME" burrow healthcheck >/dev/null 2>&1 && return 0; sleep 2; done
  return 1
}
again() { echo "  curl -fsSL $REPO_RAW/install.sh | sudo bash -s -- $*"; }

case "$cmd" in
  install)
    need_root
    LIB="${2:-}"
    [ -n "$LIB" ] || { echo "Usage: install /path/to/your/files   (Netspline shows the folders inside it)"; exit 1; }
    [ -d "$LIB" ] || { echo "There is no folder $LIB. Replace it with the path of your own files."; exit 1; }
    command -v docker >/dev/null || { echo "Docker is not installed. Install it first, then run this again."; exit 1; }
    mkdir -p "$DIR/state" "$DIR/drop" "$DIR/backups"
    fetch_compose "$DIR/compose.yaml"
    cp "$DIR/compose.yaml" "$DIR/.compose.upstream.yaml"
    if [ ! -f "$DIR/.env" ]; then
      cat > "$DIR/.env" <<EOF
LIBRARY=$(realpath "$LIB")
DROP=$DIR/drop
PORT=47823
PUBLIC_PORT=47824
PUID=$(id -u "$OWNER")
PGID=$(id -g "$OWNER")
TZ=$(cat /etc/timezone 2>/dev/null || echo UTC)
EOF
    fi
    chown -R "$OWNER": "$DIR"
    compose pull
    compose up -d
    wait_healthy || { echo "Netspline isn't responding. To see why, run: sudo docker logs $NAME"; exit 1; }
    ip=$(hostname -I 2>/dev/null | awk '{print $1}')
    port=$(grep ^PORT= "$DIR/.env" | cut -d= -f2)
    key=$(docker logs "$NAME" 2>&1 | sed -n 's/.*Setup key: \([^ ]*\).*/\1/p' | tail -1)
    echo
    echo "Netspline is running. Open https://${ip:-localhost}:${port:-47823}"
    echo "Your browser will warn that the connection isn't private, because the server made its own certificate. Choose Advanced (in Safari, Show Details) and continue."
    [ -z "$key" ] || echo "Setup key: $key"
    ;;
  address)
    # the name under which it can be reached from outside: docs/reach.md
    need_root
    [ -f "$DIR/.env" ] || { echo "Netspline isn't installed in $DIR."; exit 1; }
    case "${2:-}" in https://?*) ;; *) echo "Usage: address https://netspline.example.com"; exit 1 ;; esac
    grep -q 'ADDRESS' "$DIR/compose.yaml" || { echo "Your compose.yaml is from an older version. Run update first, or add this line under environment: BURROW_SERVE_CONNECT: $2"; exit 1; }
    set_env ADDRESS "$2"
    compose up -d
    wait_healthy || { echo "Netspline isn't responding. To see why, run: sudo docker logs $NAME"; exit 1; }
    echo "Netspline now uses the address $2"
    ;;
  update)
    # In place: the container is replaced, everything in state/ (database, certificate,
    # thumbnails) and your files stay. The database upgrades itself on start.
    need_root
    [ -f "$DIR/.env" ] || { echo "Netspline isn't installed in $DIR. If yours is in another folder, run: sudo BURROW_DIR=/that/folder bash install.sh update"; exit 1; }
    want="${2:-}"
    before=""
    if running; then
      before=$(docker exec "$NAME" burrow version 2>&1 || true)
      f="netspline-$(date +%Y%m%d-%H%M%S)-before-update.db"
      # set -e doesn't see what fails before an &&
      if ! backup_to "$f"; then
        echo "The backup failed, so nothing was updated. To update without a backup, stop Netspline first with: docker stop $NAME"
        exit 1
      fi
      echo "A backup from before the update is at $DIR/backups/$f"
    fi
    # Take the new compose.yaml, unless you edited yours (then it's left alone).
    new=$(mktemp)
    fetch_compose "$new"
    if [ ! -f "$DIR/compose.yaml" ] || cmp -s "$DIR/compose.yaml" "$new" || untouched "$DIR/compose.yaml"; then
      cp "$new" "$DIR/compose.yaml"
      rm -f "$DIR/compose.yaml.new"
    else
      cp "$new" "$DIR/compose.yaml.new"
      echo "You have changed compose.yaml, so it was left as it is. The new version of the file is compose.yaml.new."
      echo "If you move your changes into compose.override.yaml, which Docker Compose also reads, later updates can replace compose.yaml."
    fi
    cp "$new" "$DIR/.compose.upstream.yaml" && rm -f "$new"
    chown "$OWNER": "$DIR/compose.yaml" "$DIR/.compose.upstream.yaml"
    had=$(grep '^BURROW_TAG=' "$DIR/.env" | cut -d= -f2- || true)
    # A version pins that image (going back is an update to the older version); "latest" unpins.
    case "$want" in
      "") ;;
      latest) set_env BURROW_TAG "" ;;
      *) set_env BURROW_TAG "$want" ;;
    esac
    if ! compose pull; then
      set_env BURROW_TAG "$had"
      echo "The new version couldn't be downloaded, so Netspline keeps the version it had."
      exit 1
    fi
    compose up -d
    if ! wait_healthy; then
      echo "Netspline isn't responding after the update. To see why, run: sudo docker logs $NAME"
      prev=$(image_tag "$before")
      [ -n "$prev" ] && { echo "To go back to the version you had, run:"; again update "$prev"; }
      exit 1
    fi
    docker image prune -f >/dev/null
    now=$(docker exec "$NAME" burrow version 2>&1 || true)
    if [ -n "$before" ] && [ "$before" != "$now" ]; then
      echo "Netspline was updated from $before to $now."
      prev=$(image_tag "$before")
      [ -n "$prev" ] && { echo "To go back, run:"; again update "$prev"; }
    else
      echo "Netspline is running version $now."
    fi
    ;;
  uninstall)
    need_root
    compose down || true
    echo "The container was removed. Your files are unchanged. The settings, links and backups are still in $DIR, and you can delete that folder if you don't need them."
    ;;
  backup)
    f="netspline-$(date +%Y%m%d-%H%M%S).db"
    backup_to "$f"
    echo "The backup is at $DIR/backups/$f"
    ;;
  restore)
    need_root
    f="${2:-}"; [ -f "$f" ] || { echo "Usage: restore /path/to/backup.db"; exit 1; }
    compose stop
    db="$DIR/state/burrow.db"
    [ ! -f "$DIR/state/netspline.db" ] || db="$DIR/state/netspline.db"
    was="$db.before-restore"
    if [ "$f" -ef "$was" ]; then was="$was-2"; fi # going back: the way there isn't overwritten first
    if [ -f "$db" ] && ! copy_db "$db" "$was"; then
      compose start
      echo "The current database couldn't be copied, so nothing was restored. Check whether the disk is full."
      exit 1
    fi
    if ! copy_db "$f" "$db"; then
      [ ! -f "$was" ] || copy_db "$was" "$db"
      compose start
      echo "$f couldn't be copied, so Netspline still has the database it had before."
      exit 1
    fi
    chown "$OWNER": "$db"*
    compose start
    echo "Netspline now uses the backup $f."
    [ ! -f "$was" ] || echo "The previous database is at $was."
    ;;
  status)
    compose ps
    ;;
  *)
    echo "Commands: install <folder> | address <https://...> | update [version] | backup | restore <file> | status | uninstall"
    ;;
esac
