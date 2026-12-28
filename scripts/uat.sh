#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
API_URL="${HOMESTEAD_UAT_API:-http://127.0.0.1:8080}"
export DOCKER_HOST="${HOMESTEAD_DOCKER_HOST:-tcp://127.0.0.1:2375}"

readonly REGULAR_APP="uat-regular"
readonly STACK_APP="uat-stack"
readonly MARKETPLACE_ID="nginx-demo"
readonly MARKETPLACE_APP="nginx-demo"
readonly MARKETPLACE_UAT_APPS=("uat-market-detach" "uat-market-upgrade" "uat-market-rollback")
readonly COMPATIBLE_PROJECT_PREFIX="homestead-uat-compatible-"
readonly COMPATIBLE_STACK_PROJECT_PREFIX="homestead-uat-ext-stack-"
readonly UPDATABLE_PROJECT_PREFIX="homestead-uat-updatable-"
readonly PINNED_PROJECT_PREFIX="homestead-uat-pinned-"
readonly INCOMPATIBLE_CONTAINER="homestead-uat-incompatible"
readonly COMPATIBLE_COMPOSE="$ROOT_DIR/dev/uat/compatible.compose.yml"
readonly COMPATIBLE_STACK_COMPOSE="$ROOT_DIR/dev/uat/compatible-stack.compose.yml"
readonly UPDATABLE_COMPOSE="$ROOT_DIR/dev/uat/updatable.compose.yml"
readonly PINNED_COMPOSE="$ROOT_DIR/dev/uat/pinned.compose.yml"
readonly UPDATABLE_BASE_IMAGE="busybox:1.35"
readonly UPDATABLE_TARGET_IMAGE="busybox:latest"

api() {
  curl --silent --show-error --fail-with-body --connect-timeout 3 "$@"
}

require_runtime() {
  local command
  for command in curl docker python3; do
    if ! command -v "$command" >/dev/null 2>&1; then
      echo "Required command not found: $command" >&2
      return 1
    fi
  done
  if ! api "$API_URL/api/system" >/dev/null; then
    echo "Homestead API unavailable at $API_URL; start it with make dev." >&2
    return 1
  fi
  if ! api "$API_URL/api/containers" >/dev/null; then
    echo "Container API unavailable; rebuild and restart the Homestead backend, then retry." >&2
    return 1
  fi
  if ! docker info >/dev/null 2>&1; then
    echo "Docker is unavailable through $DOCKER_HOST." >&2
    return 1
  fi
}

app_status() {
  api "$API_URL/api/apps" |
    python3 -c '
import json, sys
apps = json.load(sys.stdin)
app = next((app for app in apps if app["app_name"] == sys.argv[1]), None)
print(app["status"] if app else "missing")
' "$1"
}

app_error() {
  api "$API_URL/api/apps" |
    python3 -c '
import json, sys
app = next((app for app in json.load(sys.stdin) if app["app_name"] == sys.argv[1]), None)
print(app.get("last_error", "") if app else "")
' "$1"
}

wait_for_app() {
  local name="$1"
  local status
  for _ in {1..120}; do
    status="$(app_status "$name")"
    case "$status" in
      running) return 0 ;;
      failed)
        echo "Homestead app $name failed: $(app_error "$name")" >&2
        return 1
        ;;
      missing) ;;
    esac
    sleep 1
  done
  echo "Timed out waiting for Homestead app $name; last status: $status" >&2
  return 1
}

deploy_app() {
  local name="$1"
  local domain="$2"
  local port="$3"
  local compose="$4"
  local status
  status="$(app_status "$name")"
  case "$status" in
    running)
      echo "Homestead app $name is already running."
      return 0
      ;;
    stopped)
      api -X POST -H 'Content-Type: application/json' "$API_URL/api/apps/$name/start" >/dev/null
      ;;
    missing)
      local payload
      payload="$(python3 - "$name" "$domain" "$port" "$compose" <<'PY'
import json
import sys

print(json.dumps({
    "app_name": sys.argv[1],
    "domain": sys.argv[2],
    "port": int(sys.argv[3]),
    "compose": sys.argv[4],
}))
PY
)"
      api -X POST -H 'Content-Type: application/json' --data "$payload" "$API_URL/api/apps" >/dev/null
      ;;
    *)
      echo "Homestead app $name is in state '$status'; run make uat-down before retrying." >&2
      return 1
      ;;
  esac
  wait_for_app "$name"
}

remove_app() {
  local name="$1"
  local status
  status="$(app_status "$name")"
  if [[ "$status" == "missing" ]]; then
    return 0
  fi
  api -X DELETE -H 'Content-Type: application/json' "$API_URL/api/apps/$name" >/dev/null
  for _ in {1..120}; do
    status="$(app_status "$name")"
    [[ "$status" == "missing" ]] && return 0
    if [[ "$status" == "failed" ]]; then
      echo "Homestead could not remove app $name: $(app_error "$name")" >&2
      return 1
    fi
    sleep 1
  done
  echo "Timed out waiting for Homestead to remove app $name." >&2
  return 1
}

install_marketplace_app() {
  local status
  status="$(app_status "$MARKETPLACE_APP")"
  case "$status" in
    running)
      echo "Marketplace app $MARKETPLACE_APP is already running."
      return 0
      ;;
    stopped)
      api -X POST -H 'Content-Type: application/json' "$API_URL/api/apps/$MARKETPLACE_APP/start" >/dev/null
      ;;
    missing)
      api -X POST -H 'Content-Type: application/json' "$API_URL/api/marketplace/$MARKETPLACE_ID/install" >/dev/null
      ;;
    *)
      echo "Marketplace app $MARKETPLACE_APP is in state '$status'; run make uat-down before retrying." >&2
      return 1
      ;;
  esac
  wait_for_app "$MARKETPLACE_APP"
}

up() {
  require_runtime
  local regular_compose
  regular_compose="$(cat <<'YAML'
services:
  app:
    image: alpine:3.20
    command: ["sleep", "2147483647"]
    restart: unless-stopped
YAML
)"
  local stack_compose
  stack_compose="$(cat <<'YAML'
services:
  worker-a:
    image: alpine:3.20
    command: ["sleep", "2147483647"]
    restart: unless-stopped
  worker-b:
    image: alpine:3.20
    command: ["sleep", "2147483647"]
    restart: unless-stopped
YAML
)"

  # 1. Single-container custom managed app
  deploy_app "$REGULAR_APP" "uat-regular" 19081 "$regular_compose"
  # 2. Multi-container custom managed stack
  deploy_app "$STACK_APP" "uat-stack" 19082 "$stack_compose"
  # 3. Marketplace-installed app (records source=marketplace + version)
  install_marketplace_app

  local suffix
  suffix="$(date +%s)-$$"

  # 4. Foreign single-container Compose (importable, deletable with unmanaged disclosure)
  docker compose --project-name "${COMPATIBLE_PROJECT_PREFIX}${suffix}" --file "$COMPATIBLE_COMPOSE" up --detach
  # 5. Foreign multi-container Compose stack (importable as stack; single-container delete disabled after import)
  docker compose --project-name "${COMPATIBLE_STACK_PROJECT_PREFIX}${suffix}" --file "$COMPATIBLE_STACK_COMPOSE" up --detach
  # 6. Foreign updatable Compose container (older busybox tagged as busybox:latest for real registry diff checks)
  docker pull "$UPDATABLE_BASE_IMAGE" >/dev/null
  docker tag "$UPDATABLE_BASE_IMAGE" "$UPDATABLE_TARGET_IMAGE"
  docker compose --project-name "${UPDATABLE_PROJECT_PREFIX}${suffix}" --file "$UPDATABLE_COMPOSE" up --detach --pull never
  # 7. Foreign digest-pinned Compose container (Update disabled because image is immutable)
  local pinned_digest
  pinned_digest="$(docker image inspect alpine:3.20 --format '{{index .RepoDigests 0}}' 2>/dev/null || true)"
  if [[ -n "$pinned_digest" ]]; then
    HOMESTEAD_UAT_PINNED_IMAGE="$pinned_digest" \
      docker compose --project-name "${PINNED_PROJECT_PREFIX}${suffix}" --file "$PINNED_COMPOSE" up --detach
  else
    echo "Skipping digest-pinned UAT container (alpine:3.20 has no RepoDigest locally)." >&2
  fi
  # 8. Foreign standalone non-Compose container (not importable, no Compose update, deletable with disclosure)
  if ! docker container inspect "$INCOMPATIBLE_CONTAINER" >/dev/null 2>&1; then
    docker run --detach --name "$INCOMPATIBLE_CONTAINER" \
      --label homestead.uat=true \
      --restart unless-stopped alpine:3.20 sleep 2147483647
  fi
  status
}

status() {
  api "$API_URL/api/containers" |
    python3 -c '
import json, sys
print("NAME\tIMAGE\tSTATUS\tORIGIN\tIMPORTABLE\tDELETABLE")
for container in json.load(sys.stdin):
    if container["name"].startswith("homestead-uat-") or container["name"].startswith("homestead-nginx-demo"):
        print("{}\t{}\t{}\t{}\t{}\t{}".format(
            container["name"],
            container.get("image", ""),
            container["status"],
            container["origin"],
            "yes" if container["can_import"] else "no",
            "yes" if container.get("can_delete", False) else "no",
        ))
'
}

down() {
  local command
  for command in curl docker python3; do
    if ! command -v "$command" >/dev/null 2>&1; then
      echo "Required command not found: $command" >&2
      return 1
    fi
  done
  if ! docker info >/dev/null 2>&1; then
    echo "Docker is unavailable through $DOCKER_HOST." >&2
    return 1
  fi
  if api "$API_URL/api/apps" >/dev/null; then
    remove_app "$REGULAR_APP"
    remove_app "$STACK_APP"
    remove_app "$MARKETPLACE_APP"
    local market_app
    for market_app in "${MARKETPLACE_UAT_APPS[@]}"; do
      remove_app "$market_app"
    done
  else
    echo "Homestead app API unavailable; skipping app removal and cleaning Docker UAT containers." >&2
  fi
  local project
  local projects
  projects="$(docker ps --all --filter label=com.docker.compose.project \
    --format '{{.Label "com.docker.compose.project"}}' | sort -u)"
  while IFS= read -r project; do
    if [[ "$project" == "$COMPATIBLE_PROJECT_PREFIX"* ]]; then
      docker compose --project-name "$project" --file "$COMPATIBLE_COMPOSE" down --volumes --remove-orphans
    elif [[ "$project" == "$COMPATIBLE_STACK_PROJECT_PREFIX"* ]]; then
      docker compose --project-name "$project" --file "$COMPATIBLE_STACK_COMPOSE" down --volumes --remove-orphans
    elif [[ "$project" == "$UPDATABLE_PROJECT_PREFIX"* ]]; then
      docker compose --project-name "$project" --file "$UPDATABLE_COMPOSE" down --volumes --remove-orphans
    elif [[ "$project" == "$PINNED_PROJECT_PREFIX"* ]]; then
      HOMESTEAD_UAT_PINNED_IMAGE="alpine:3.20" \
        docker compose --project-name "$project" --file "$PINNED_COMPOSE" down --volumes --remove-orphans
    fi
  done <<< "$projects"
  if docker container inspect "$INCOMPATIBLE_CONTAINER" >/dev/null 2>&1; then
    docker container rm --force "$INCOMPATIBLE_CONTAINER" >/dev/null
  fi
}

case "${1:-}" in
  up) up ;;
  status) require_runtime; status ;;
  down) down ;;
  *)
    echo "Usage: $0 {up|status|down}" >&2
    exit 2
    ;;
esac
