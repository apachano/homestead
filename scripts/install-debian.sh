#!/usr/bin/env bash
set -euo pipefail

# One-time/idempotent Debian installer and migrator for Homestead Manager's
# versioned release layout and socket-activated homestead-updater helper.
# Preserves /etc/homestead/marketplace.json, /var/lib/homestead, and docker-socket-proxy.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
MANAGER_BIN="${MANAGER_BIN:-${REPO_ROOT}/homestead-manager}"
UPDATER_BIN="${UPDATER_BIN:-${REPO_ROOT}/homestead-updater}"
INITIAL_VERSION="${INITIAL_VERSION:-}"
BASE_DIR="/opt/homestead"
RELEASES_DIR="${BASE_DIR}/releases"

if [ ! -x "$MANAGER_BIN" ]; then
  echo "Missing executable manager binary at ${MANAGER_BIN}. Run 'make build' first." >&2
  exit 1
fi
if [ ! -x "$UPDATER_BIN" ]; then
  echo "Missing executable updater binary at ${UPDATER_BIN}. Run 'make build' first." >&2
  exit 1
fi
if [ -z "$INITIAL_VERSION" ]; then
  INITIAL_VERSION="$("$MANAGER_BIN" -version | python3 -c 'import json, sys; print(json.load(sys.stdin).get("version", "").strip().lstrip("v"))')"
fi
if [ -z "$INITIAL_VERSION" ]; then
  echo "Could not determine release version from ${MANAGER_BIN} -version; set INITIAL_VERSION explicitly." >&2
  exit 1
fi
if ! [[ "$INITIAL_VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "Invalid INITIAL_VERSION '${INITIAL_VERSION}'; expected semver like 0.4.0 or 0.4.0-beta.1." >&2
  exit 1
fi
RELEASE_DIR="${RELEASES_DIR}/${INITIAL_VERSION}"

sudo id homestead >/dev/null 2>&1 || sudo useradd --system --home-dir /var/lib/homestead --shell /usr/sbin/nologin homestead
sudo docker compose -f "${REPO_ROOT}/docker-compose.yml" up -d docker-socket-proxy

sudo install -d -m 0755 "$BASE_DIR" "$RELEASES_DIR" "$RELEASE_DIR" /etc/homestead /var/lib/homestead-updater
sudo install -d -o homestead -g homestead -m 0700 /var/lib/homestead /var/lib/homestead/backups

# Install manager into its versioned directory and swap current symlink atomically.
sudo install -o root -g root -m 0755 "$MANAGER_BIN" "${RELEASE_DIR}/homestead-manager"
if [ -L "${BASE_DIR}/current" ]; then
  OLD_TARGET="$(readlink "${BASE_DIR}/current")"
  if [ "$OLD_TARGET" != "releases/${INITIAL_VERSION}" ]; then
    sudo ln -sf "$OLD_TARGET" "${BASE_DIR}/.previous.tmp"
    sudo mv -Tf "${BASE_DIR}/.previous.tmp" "${BASE_DIR}/previous"
  fi
fi
sudo ln -sf "releases/${INITIAL_VERSION}" "${BASE_DIR}/.current.tmp"
sudo mv -Tf "${BASE_DIR}/.current.tmp" "${BASE_DIR}/current"

# Keep proxy compose reference and preserve any existing marketplace catalog.
sudo install -m 0644 "${REPO_ROOT}/docker-compose.yml" "${BASE_DIR}/docker-compose.yml"
if ! sudo test -e /etc/homestead/marketplace.json; then
  sudo install -m 0644 "${REPO_ROOT}/marketplace/catalog.json" /etc/homestead/marketplace.json
else
  echo "Preserving existing /etc/homestead/marketplace.json"
fi

# Install privileged socket-activated updater helper.
sudo install -o root -g root -m 0755 "$UPDATER_BIN" /usr/local/sbin/homestead-updater
sudo install -m 0644 "${REPO_ROOT}/deploy/homestead-updater.socket" /etc/systemd/system/homestead-updater.socket
sudo install -m 0644 "${REPO_ROOT}/deploy/homestead-updater.service" /etc/systemd/system/homestead-updater.service
sudo install -m 0644 "${REPO_ROOT}/deploy/homestead-manager.service" /etc/systemd/system/homestead-manager.service

sudo systemctl daemon-reload
sudo systemctl enable homestead-updater.socket
# Stop any warm updater daemon and restart the socket so the new unit and binary take effect.
sudo systemctl stop homestead-updater.service || true
sudo systemctl restart homestead-updater.socket
sudo systemctl enable homestead-manager
sudo systemctl restart homestead-manager

echo "Installed Homestead Manager ${INITIAL_VERSION} at ${BASE_DIR}/current -> releases/${INITIAL_VERSION}"
sudo systemctl is-active homestead-updater.socket homestead-manager
