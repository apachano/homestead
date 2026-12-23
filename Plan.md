# Phase 1 Implementation Plan: Homestead Manager Core (rev. 2)

> **Target Environment:** Native Linux development machine
> **Stack:** Go (backend) + SolidJS / TypeScript (frontend) + `docker-socket-proxy` + `hashicorp/mdns`
> **Conventions:** Adheres strictly to `STYLE_GUIDE.md` (rev. 2)

---

## 1. Phase 1 Objectives & Scope

**Deployment boundary:** the Homestead Manager binary and web UI run directly on
the Linux host, never inside an application container. The host process owns UDP
port 5353 for mDNS and TCP port 80 for the reverse proxy. The only containerized
component is `tecnativa/docker-socket-proxy`, published only on
`127.0.0.1:2375`; the host manager communicates with Docker exclusively through
that restricted endpoint.

Phase 1 delivers a standalone, locally runnable **Homestead Manager** binary and web UI capable of:

1. Talking to the host Docker daemon exclusively through a restricted `tecnativa/docker-socket-proxy` on `127.0.0.1:2375`.
2. Deploying, starting, stopping, and deleting multi-container compose stacks in an isolated workspace, **after validating the compose file against a deny-by-default security policy**.
3. Streaming real-time telemetry (CPU %, memory, network I/O, lifecycle state) for Homestead-owned containers to the UI over SSE.
4. Announcing `.local` hostnames via a single mDNS server, bootstrapping on `appliance.local` (with collision fallback) and hot-reloading to `<servername>.local` and `settings.<servername>.local` without a restart.
5. Routing browsers from those hostnames to the right local port through a built-in Host-header reverse proxy (mDNS resolves names to IPs only, never ports).
6. Providing a reactive SolidJS dashboard with a Compose deployment modal, a per-app address modal, and a delete confirmation.
7. Listing locally approved marketplace apps and installing their validated Compose templates with one action.

### Explicitly deferred (not Phase 1)

- **Authentication and remote administration.** Phase 1 admin access is loopback-only (see Decision 3). Remote admin from another device requires auth and is a Phase 2 prerequisite.
- TLS, image builds (`build:` in compose), backups of volumes, multi-node clustering.

---

## 2. Key Design Decisions

| #   | Decision                                                                                                                                                                                                                                                            | Why                                                                                                                                                  |
| --- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1   | **Persistent data dir**, `HOMESTEAD_DATA_DIR` (default `$XDG_STATE_HOME/homestead`, else `~/.local/state/homestead`), mode `0700`. Not `/tmp`.                                                                                                                       | `/tmp` is often tmpfs and wiped on reboot, leaving containers running with no state or mDNS records.                                                 |
| 2   | **Lifecycle operations are asynchronous.** Deploy/start/stop/delete return `202 Accepted`, run on a context detached from the HTTP request (per-op timeout), and expose a transitional `status` on the stack. A second operation on a busy app returns `409`.        | `up -d` can pull images for minutes; a client disconnect must not kill it mid-pull and leave a half-deployed stack.                                  |
| 3   | **The manager API binds `127.0.0.1:8080` only.** The built-in proxy on `:80` is the only LAN-facing listener and serves `settings.*` and `/api/*` to loopback clients only; LAN clients can reach app domains and the portal placeholder.                             | An unauthenticated API that can deploy containers must not be LAN-reachable. This also blocks CSRF and DNS rebinding from remote origins.           |
| 4   | **The mDNS registry is itself the `mdns.Zone`.** It answers queries from an in-memory map under `sync.RWMutex`; records change live with no server teardown.                                                                                                        | Avoids resolution gaps and :5353 rebind races from rebuilding the server on every change.                                                            |
| 5   | **Compose files are parsed into a typed model (`compose-spec/compose-go`) and validated by `internal/compose/policy.go` before anything touches disk.**                                                                                                              | The socket proxy limits the Docker API, but YAML can still request host-level access (`privileged`, host mounts).                                    |
| 6   | **Compose subprocesses get a minimal environment** (`PATH`, `HOME`, `DOCKER_HOST` only), never the manager's full environment.                                                                                                                                       | Prevents host secrets leaking into compose variable interpolation.                                                                                   |
| 7   | **`state.json` is the source of truth for app metadata; Docker is the source of truth for runtime state.** Startup reconciles the two.                                                                                                                               | Containers survive manager restarts; metadata must too.                                                                                              |

---

## 3. Repository & Directory Structure

```text
homestead-manager/
├── Makefile                            # build (frontend → embed copy → go build), test, lint
├── .github/workflows/ci.yml            # tsc, eslint, prettier, vitest, golangci-lint, go test -race
├── .gitignore                          # dist/, bin/, backend/internal/api/static/*, .dev-data/
├── dev/
│   ├── docker-compose.proxy.yml        # Local docker-socket-proxy sandbox (pinned image)
│   └── uat/
│       └── compatible.compose.yml      # Valid external Compose project for UAT/import checks
├── scripts/
│   └── uat.sh                          # Start, inspect, and clean up named UAT resources
├── backend/
│   ├── go.mod                          # go 1.22+ (method+path mux patterns, r.PathValue)
│   ├── go.sum
│   ├── .golangci.yml
│   ├── cmd/
│   │   └── homestead-manager/
│   │       └── main.go                 # Wiring, startup sequence, graceful shutdown
│   └── internal/
│       ├── api/
│       │   ├── router.go               # Mux, static embed, route table
│       │   ├── middleware.go           # Request ID, slog access log, recover, JSON/Origin/Host checks
│       │   ├── responses.go            # writeJSON, writeError, writeServiceError (errors.Is/As mapping)
│       │   ├── app_handlers.go         # /api/apps/*
│       │   ├── system_handlers.go      # /api/system/*
│       │   ├── telemetry_handler.go    # GET /api/telemetry (SSE)
│       │   ├── sse_broker.go           # Subscribe/unsubscribe, fan-out, heartbeat source
│       │   ├── static/                 # Copied frontend build (go:embed); contents gitignored
│       │   └── *_test.go
│       ├── config/
│       │   ├── config.go               # Typed Config, defaults, startup validation
│       │   └── config_test.go
│       ├── compose/
│       │   ├── manager.go              # Workspace + `docker compose` runner, per-app locks
│       │   ├── policy.go               # Deny-by-default compose validation
│       │   └── *_test.go               # One test case per denied key
│       ├── docker/
│       │   ├── manager.go              # All-origin container discovery, lifecycle, and import
│       │   └── *_test.go
│       ├── mdns/
│       │   ├── registry.go             # Thread-safe Zone implementation
│       │   ├── probe.go                # Hostname collision probe (miekg/dns over multicast)
│       │   ├── addresses.go            # LAN IP selection (skips docker0, br-*, veth*)
│       │   └── *_test.go               # Includes -race concurrency tests
│       ├── proxy/
│       │   ├── router.go               # Host-header reverse proxy, loopback-only guard for admin hosts
│       │   └── router_test.go
│       └── system/
│           ├── state.go                # Atomic state.json persistence + mutex
│           └── state_test.go
└── frontend/
    ├── package.json
    ├── tsconfig.json                   # strict, noUncheckedIndexedAccess, exactOptionalPropertyTypes
    ├── vite.config.ts                  # Dev server proxies /api → 127.0.0.1:8080 (no CORS needed)
    ├── eslint.config.js
    ├── .prettierrc
    └── src/
        ├── index.tsx
        ├── App.tsx
        ├── types/
        │   ├── appTypes.ts             # DeployAppRequest, AppStack, MdnsUpdateRequest
        │   ├── containerTypes.ts       # ContainerTelemetry, isContainerTelemetry, isContainerTelemetryList
        │   ├── systemTypes.ts          # SystemState, RenameSystemRequest
        │   └── apiTypes.ts             # ApiErrorResponse + guard
        ├── styles/
        │   ├── tokens.css              # Semantic CSS variables (--color-*, --space-*, --radius-*)
        │   ├── sharedStyles.module.css # Shared classes, tokens only
        │   ├── sharedStyles.ts         # Typed role → class map
        │   └── layout.ts               # BREAKPOINTS constants
        ├── context/
        │   └── ThemeContext.tsx
        ├── services/
        │   ├── apiClient.ts            # Typed fetch wrapper with structured error parsing
        │   ├── appService.ts
        │   ├── systemService.ts
        │   └── telemetryService.ts     # EventSource lifecycle + backoff
        ├── hooks/
        │   ├── useTelemetryStream.ts   # createStore keyed by container ID
        │   ├── useAppStacks.ts         # Fetches stacks; polls every 2s while any is transitional
        │   └── useFocusTrap.ts
        ├── utils/
        │   ├── typeGuards.ts           # isRecord
        │   ├── formValidators.ts       # app_name, domain, port, server_name
        │   └── statusMapping.ts        # Docker state / stack status → badge variant
        ├── components/
        │   ├── StatusBadge.tsx
        │   └── TelemetryBar.tsx
        ├── modals/
        │   ├── ComposeDeployModal.tsx
        │   ├── MdnsConfigModal.tsx
        │   └── ConfirmDeleteModal.tsx
        ├── modules/
        │   ├── SetupBannerModule.tsx
        │   └── AppGridModule.tsx
        ├── templates/
        │   └── SettingsShellTemplate.tsx
        └── pages/
            └── SettingsPage.tsx
```

Test files (`*.test.ts(x)`, `*_test.go`) live beside the code they cover.

### Configuration (`internal/config`, read once at startup)

| Variable                    | Default                                      | Notes                                                                                   |
| --------------------------- | -------------------------------------------- | --------------------------------------------------------------------------------------- |
| `HOMESTEAD_DOCKER_HOST`     | `tcp://127.0.0.1:2375`                       | Startup fails for `unix://` or non-loopback hosts.                                      |
| `HOMESTEAD_DATA_DIR`        | `$XDG_STATE_HOME/homestead`                  | Created or corrected to mode `0700`. Holds `state.json` and `apps/<app_name>/`.         |
| `HOMESTEAD_API_ADDR`        | `127.0.0.1:8080`                             | Must be loopback in Phase 1.                                                            |
| `HOMESTEAD_PROXY_ADDR`      | `:80`                                        | Needs `setcap 'cap_net_bind_service=+ep'` on the binary; use `:8081` for local dev.     |
| `HOMESTEAD_MDNS_INTERFACE`  | _(auto)_                                     | Optional override for LAN IP selection.                                                 |
| `HOMESTEAD_LOG_LEVEL`       | `info`                                       | `slog` JSON handler.                                                                    |

---

## 4. Step-by-Step Implementation Milestones

Every step ends with a **gate**. Do not start the next step until the gate passes.

### Step 0: Scaffolding & Tooling

- Create the repository skeleton, `Makefile`, `.gitignore`, and CI workflow.
- Configure strict `tsconfig.json`, ESLint (`typescript-eslint` strict-type-checked + `eslint-plugin-solid`), Prettier, `.golangci.yml` (`errcheck`, `govet`, `staticcheck`, `gosec`, `revive`), and `goimports -local homestead`.
- `make build` order: build frontend → copy `frontend/dist` into `backend/internal/api/static/` (`go:embed` cannot reach outside the module) → `go build`.

**Gate:** CI runs green on an empty skeleton (all linters, `tsc --noEmit`, `go test -race ./...`).

---

### Step 1: Local Security Sandbox (`dev/docker-compose.proxy.yml`)

- Image: `tecnativa/docker-socket-proxy`, **pinned to a specific version tag** (not `:latest`).
- Port binding: `127.0.0.1:2375:2375` (loopback only).
- Enabled: `CONTAINERS=1`, `IMAGES=1`, `NETWORKS=1`, `VOLUMES=1`, `POST=1`, `INFO=1`, `PING=1`, `VERSION=1`.
- Disabled (`0`): `AUTH`, `SECRETS`, `SWARM`, `SYSTEM`, `NODES`, `TASKS`, `EXEC`, `BUILD`.

**Gate:**
- `docker compose -f dev/docker-compose.proxy.yml up -d`; `curl -s http://127.0.0.1:2375/version` returns daemon metadata.
- From another LAN device, port `2375` is unreachable.
- `curl -s http://127.0.0.1:2375/exec/x/start -X POST` is denied.

---

### Step 2: Config, Logging & State (`internal/config`, `internal/system`)

- `config.Load()` builds a typed `Config`, applies defaults, and validates (loopback-only Docker host and API address, writable data dir).
- `slog` JSON logger; request-ID middleware. Never log request bodies, compose contents, or environment values.
- `state.go`: `State{ServerName, IsConfigured, Apps map[string]AppRecord}`; JSON keys `server_name`, `is_configured`, `apps`. Writes are **atomic** (write temp file, `fsync`, rename, then `fsync` the parent directory) under a mutex. Remove the temp file on every failure path. `AppRecord` holds `domain`, `port`, `status`, `last_error`.
- Validators (shared with request `Validate()` methods):
  - `app_name`: `^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`
  - `domain` and `server_name`: lowercase DNS label (`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`), rejecting reserved names (`settings`, `appliance`, the current server name) and domains already assigned to another app.
  - `port`: integer in the range `1` through `65535`.

**Gate:** table-driven tests for config validation (rejects `unix://` and non-loopback hosts), validators, and state persistence (including crash-safety: a partial temp file never replaces `state.json`).

---

### Step 3: Docker Client & Telemetry (`internal/docker`)

- Client built from `Config.DockerHost` with `client.WithAPIVersionNegotiation()`. A failed ping puts the manager in **degraded mode**: startup continues, `docker_reachable=false`, retries every 5s, and compose operations return `503 docker_unavailable`.
- Collector on a 2-second ticker:
  - List all Docker containers, including stopped containers, without filtering by Compose project or origin.
  - Mark containers as `homestead` when their project is a saved Homestead app or imported project; otherwise mark them `foreign`.
  - Permit direct start/stop by validated Docker ID for either origin. Import is explicit and only offered when a valid Compose source is accessible.
  - `ContainerStatsOneShot` through a bounded worker pool with a per-container timeout.
  - **CPU %** is computed from the delta against the previous sample kept per container ID (one-shot stats do not reliably include usable `precpu` data); prune the map for vanished containers.
  - **Memory** is working set (usage minus inactive file cache); **network** is cumulative Rx/Tx summed across interfaces.
- The collector exposes the latest snapshot through a small `TelemetrySource` interface **defined in `internal/api`** (consumer-defined, per the guide); the SSE broker lives in `api`.

**Gate:** unit tests confirm foreign and stopped containers appear in snapshots, imported projects are marked managed, and container IDs are validated before lifecycle commands; manual check that foreign containers can be started/stopped and imported without recreating the project.

---

### Step 4: Compose Policy & Manager (`internal/compose`)

**Policy (`policy.go`)**: parse the submitted YAML with `compose-go` into a typed project (with an empty interpolation environment), then reject, with an error naming the offending service and key:

- `privileged: true`; `pid`, `ipc`, `uts`, `cgroup`, `userns_mode` set to `host`; `network_mode: host`
- `cap_add` entries outside the allowlist (`CHOWN`, `SETGID`, `SETUID`, `NET_BIND_SERVICE`)
- any `devices`, `security_opt`, `volumes_from`, `build`, `include`, or `extends` pointing outside the app directory
- bind-mount sources that, after `filepath.Clean` and `EvalSymlinks`, fall outside `<DATA_DIR>/apps/<app_name>/`; any mount of the Docker socket; `env_file` paths outside the app directory
- an `app_name` failing validation
- unknown service keys and port entries that do not bind the app's configured TCP port to `127.0.0.1`

Named volumes are allowed. Bind-mount sources that do not exist are rejected rather than created by Docker. Validation runs **before** anything is written to disk.

**Manager (`manager.go`)**:
- Workspace: `<DATA_DIR>/apps/<app_name>/docker-compose.yml` (raw submitted YAML, mode `0600`).
- Execution via `exec.CommandContext(ctx, "docker", "compose", "-p", "homestead-"+appName, "-f", composePath, ...)` with `cmd.Env` limited to `PATH`, `HOME`, and `DOCKER_HOST`. The context is detached from the HTTP request and carries a per-operation timeout (deploy 10 min, others 2 min).
- A per-app lock serializes operations; a second concurrent operation returns `ErrConflict`.
- Operations and status transitions:
  - `Deploy`: validate → write file → status `deploying` → `up -d` → `running` (or `failed` with `last_error`) → publish hostname and route.
  - `Start` / `Stop`: `starting` → `running`; `stopping` → `stopped`.
  - `Delete`: status `deleting` → `down --volumes --remove-orphans` → remove app directory → remove hostname, route, and state entry. **If `down` fails, keep the directory and state** and set `failed` with the error so the user can retry.
  - `UpdateDomain`: validate → update state → update hostname and route; no stack restart.
- The manager depends on small consumer-defined interfaces (`HostPublisher`, `RouteRegistrar`) satisfied by `mdns` and `proxy`.
- At startup, verify `docker compose version` succeeds and fail with a clear message if the plugin is missing.

**Gate:** `policy_test.go` has one failing case per denied key above plus a passing multi-service example (`nginx:alpine` + `redis:alpine`); manager tests cover the lock (`ErrConflict`), detached-context behavior, and delete-failure semantics using a fake command runner.

---

### Step 5: mDNS Registry & Reverse Proxy (`internal/mdns`, `internal/proxy`)

**Registry (`registry.go`)**: implements the `hashicorp/mdns` `Zone` interface.
- Records: `map[string]HostRecord` (logical key such as `system-settings`, `system-portal`, `app-jellyfin` → hostname), guarded by `sync.RWMutex`. Methods `SetHost`, `RemoveHost`, `SetSystemName`. Queries are answered from the map on demand, so changes are live.
- One `mdns.Server` on UDP `5353` for the process lifetime. Record TTL is short (120s) to bound stale caches on other devices after renames.
- **Addresses (`addresses.go`)**: answer with LAN IPv4 addresses from interfaces that are up and multicast-capable, excluding loopback, `docker0`, `br-*`, and `veth*`; honor `HOMESTEAD_MDNS_INTERFACE`.
- **Collision probing (`probe.go`)**: before announcing `appliance.local` (and before applying a rename), send probe queries via `miekg/dns` over multicast (three probes, 250 ms apart). Any answer means the name is taken, so try `appliance-2` through `appliance-10`, then fail with `ErrConflict`.
- `SetSystemName(name)`: probe the new names, **add** `<name>.local` and `settings.<name>.local`, then remove `appliance.local` (add before remove, so there is no gap).
- Verify behavior alongside `avahi-daemon` running and stopped (shared use of port 5353).

**Proxy (`router.go`)**: listens on `HOMESTEAD_PROXY_ADDR`.
- `settings.<name>.local` and `appliance.local` → `127.0.0.1:8080`, **only when the remote address is loopback**; otherwise `403`.
- `<name>.local` → in-process static portal placeholder page.
- `<app-domain>.local` → `127.0.0.1:<app port>`.
- Unknown Host → `404`. Routes are updated live from the same state mutations that update the registry.

**Gate:** `-race` tests for concurrent `SetHost`/`RemoveHost` while queries are served; proxy tests for host routing, the loopback guard, and unknown hosts; manual `dig -p 5353 @224.0.0.251 appliance.local` returns the LAN IP and no `docker0` address.

---

### Step 6: Go HTTP & SSE API (`internal/api`)

Middleware (outermost first): request ID → `slog` access log (no bodies) → panic recovery → Host allowlist (`localhost:8080`, `127.0.0.1:8080`, `appliance.local`, `settings.<name>.local`) → Origin check (if an `Origin` header is present it must match the Host) → require `Content-Type: application/json` on mutating methods (`415` otherwise). `appliance.local` remains allowlisted only while the system is unconfigured. No CORS middleware: the UI is same-origin, and the Vite dev server proxies `/api`.

All request bodies use `http.MaxBytesReader` + `DisallowUnknownFields` + a `Validate()` method whose messages are safe to return. Domain packages expose `ErrNotFound`, `ErrInvalidInput`, `ErrConflict`, `ErrDockerUnavailable`; `writeServiceError` maps them to `404`, `422`, `409`, `503`, and anything else to `500 "internal error"` with details only in logs.

| Method   | Endpoint                 | Request / Response                                                              | Action                                                                                                      |
| :------- | :----------------------- | :------------------------------------------------------------------------------ | :---------------------------------------------------------------------------------------------------------- |
| `GET`    | `/api/system`            | `200` → `SystemState`                                                           | Returns `server_name`, `is_configured`, active `.local` hostnames, `docker_reachable`.                      |
| `POST`   | `/api/system/rename`     | `{ "server_name": "mycloud" }` → `200`                                          | Validates, probes, persists, hot-reloads hostnames and routes.                                              |
| `GET`    | `/api/apps`              | `200` → `AppStack[]`                                                            | Lists stacks with `status`, `last_error`, domain, port, and whether a lifecycle operation still holds its lock. |
| `GET`    | `/api/containers`        | `200` → `ContainerTelemetry[]`                                                   | Lists running and stopped containers from all Docker origins, with `origin` and `can_import` fields.         |
| `POST`   | `/api/containers/{id}/start` | `202`                                                                        | Starts any discovered container by validated Docker ID.                                                     |
| `POST`   | `/api/containers/{id}/stop`  | `202`                                                                        | Stops any discovered container by validated Docker ID.                                                     |
| `POST`   | `/api/containers/{id}/import` | `201`                                                                       | Stores an accessible existing Compose project and marks its containers Homestead-managed.                  |
| `GET`    | `/api/apps/{name}/logs`  | `200` → `{ "logs": "...", "truncated": false }`                               | Returns at most 200 lines per service and 1 MiB of Compose logs.                                              |
| `POST`   | `/api/apps`              | `DeployAppRequest` → `202`                                                      | Runs policy validation synchronously (`422` on rejection), then deploys asynchronously.                     |
| `POST`   | `/api/apps/{name}/start` | `202`                                                                           | Starts the stack. `409` if another operation is in flight.                                                  |
| `POST`   | `/api/apps/{name}/stop`  | `202`                                                                           | Stops the stack.                                                                                            |
| `DELETE` | `/api/apps/{name}`       | `202`                                                                           | Tears down containers and volumes, removes workspace, hostname, and route.                                  |
| `PATCH`  | `/api/apps/{name}/mdns`  | `{ "domain": "movies", "port": 8096 }` → `200`                                  | Updates hostname and proxy route live.                                                                      |
| `GET`    | `/api/telemetry`         | `text/event-stream`                                                             | Full all-origin `ContainerTelemetry[]` snapshot every 2 seconds, sent immediately on connect.               |

**SSE handler:** sets `Content-Type: text/event-stream`, subscribes via the broker (`Subscribe` returns a buffered channel plus an `unsubscribe` func, which the handler defers), and selects on `r.Context().Done()`, the client channel, and a 15-second heartbeat ticker (`: keepalive`). Flushes after every write. Only the broker closes channels, under its mutex. Slow clients drop frames (safe because each frame is a full snapshot). No `Last-Event-ID` replay.

**Gate:** handler tests for each status mapping; middleware tests (wrong Content-Type → `415`, foreign Origin → `403`, bad Host → `403`); `-race` broker tests (subscribe/unsubscribe/broadcast concurrently); a deploy request that fails policy returns `422` and writes nothing to disk.

---

### Step 7: Frontend Foundation (`styles/`, `types/`, `context/`, `utils/`)

- `tokens.css`: dark default with `[data-theme='light']` overrides; semantic names only (`--color-surface`, `--color-status-running`, spacing `--space-xs` … `--space-xl`).
- `sharedStyles.module.css` + `sharedStyles.ts`: cards, grids, form inputs, primary/danger buttons, modal backdrop/panel/title/close button, status badges.
- `ThemeContext.tsx`: exposes `{ sharedStyles, mode, setMode }`; `mode` is an accessor; theme switching sets `data-theme` on `<html>`.
- Wire types (property names exactly match the Go JSON tags, all `readonly`):

```ts
export const CONTAINER_STATUSES = [
  'created', 'running', 'paused', 'restarting', 'removing', 'exited', 'dead',
] as const;
export type ContainerStatus = (typeof CONTAINER_STATUSES)[number];

export interface ContainerTelemetry {
  readonly id: string;
  readonly name: string;
  readonly app_name: string;
  readonly status: ContainerStatus;
  readonly cpu_percent: number;
  readonly memory_bytes: number;
  readonly network_rx_bytes: number;
  readonly network_tx_bytes: number;
}

export const APP_STATUSES = [
  'deploying', 'running', 'starting', 'stopping', 'stopped', 'deleting', 'failed',
] as const;
export type AppStatus = (typeof APP_STATUSES)[number];

export interface AppStack {
  readonly app_name: string;
  readonly domain: string;
  readonly port: number;
  readonly status: AppStatus;
  readonly last_error: string; // empty string when none
  readonly operation_in_progress: boolean;
}

export interface SystemState {
  readonly server_name: string;
  readonly is_configured: boolean;
  readonly hostnames: readonly string[];
  readonly docker_reachable: boolean;
}
```

- Guards: `isRecord`, `isContainerTelemetry`, `isContainerTelemetryList`, `isAppStack`, `isSystemState`, `isApiErrorResponse`, all with JSDoc.
- `statusMapping.ts`: maps `ContainerStatus`/`AppStatus` to badge variants (running → Running; exited/dead → Exited; created/restarting/paused/removing and deploying/starting/stopping/deleting → transitional; failed → Error).

**Gate:** Vitest covers every guard (one valid payload and one failing case per field), every validator in `formValidators.ts`, and `statusMapping.ts`; `tsc --noEmit` and ESLint clean.

---

### Step 8: Reactive Data Layer (`services/`, `hooks/`)

- `apiClient.ts`: typed fetch wrapper; parses `{ "error": { "code", "message" } }` into a typed error; always sends `Content-Type: application/json` on mutating calls.
- `telemetryService.ts`: opens `EventSource('/api/telemetry')`, runs each frame through `isContainerTelemetryList` (drops and, in development, logs invalid frames). The browser handles ordinary reconnects; when `readyState` is `CLOSED` the service reconnects manually with exponential backoff (`SSE_RECONNECT_BASE_MS` 1s doubling to `SSE_RECONNECT_MAX_MS` 30s) and resets on success.
- `useTelemetryStream.ts`: `createStore` keyed by container ID; closes the stream in `onCleanup`; exposes connection state for the shell indicator.
- `useAppStacks.ts`: loads `GET /api/apps` and polls every 2 seconds only while any stack has a transitional status.
- `useFocusTrap.ts`: shared focus trap for modals.

**Gate:** Vitest for backoff behavior (fake timers), frame rejection, and store updates; manual check that killing the Go process shows a disconnected indicator and recovery after restart.

---

### Step 9: UI Components, Modals, Modules (`components/`, `modals/`, `modules/`, `templates/`, `pages/`)

- **`SettingsShellTemplate.tsx`:** node identity (`appliance.local` or `settings.<servername>.local`), SSE connection indicator, a degraded-mode banner when `docker_reachable` is false, and the primary **"+ Deploy Stack"** button.
- **`SetupBannerModule.tsx`:** visible when `!systemState.is_configured`; inline input to name the server (validated with `formValidators`), shows rename errors (including collision).
- **`AppGridModule.tsx`:** app cards open `AppDetailsModal`; cards show status, address, and port.
- **`AppDetailsModal.tsx`:** configuration tab with domain/port settings and lifecycle controls; logs tab loads a bounded recent log tail from `GET /api/apps/{name}/logs`.
- **`AppOverviewPanel.tsx`:** validates and saves local domain and published port settings.
- **`AppLogsPanel.tsx`:** loads and refreshes recent Compose logs with loading, error, and truncation states.
- **`ComposeDeployModal.tsx`:** inputs for app name, `.local` subdomain, port, and a monospace textarea; displays `422` policy errors verbatim. Parent owns visibility via `<Show when={isDeployModalOpen()}>`; the modal takes `onClose` (no `isOpen` prop).
- **`ConfirmDeleteModal.tsx`:** names the app and states that volumes will be deleted.
- All modals implement the guide's dismissal and accessibility contract (close button, backdrop, Escape, `role="dialog"`, focus trap and restore).

**Gate:** component and modal tests with `@solidjs/testing-library` (modal dismissal paths and listener cleanup, disabled controls while transitional); `tsc`, ESLint, Prettier clean.

---

## 5. Startup & Shutdown Sequence (`cmd/homestead-manager/main.go`)

1. Load and validate config; create the data dir (`0700`); initialize `slog`.
2. Verify `docker compose version`; ping Docker (failure → degraded mode, not exit).
3. Load `state.json` (create the default if absent).
4. Select LAN addresses; start the single mDNS server with the registry as its zone.
5. If unconfigured: probe and register `appliance.local`. Otherwise register `<name>.local`, `settings.<name>.local`, and every app domain from state.
6. Start the proxy with routes built from state.
7. **Reconcile:** compare each `AppRecord` with Docker (by compose project label). Mark each `running`, `stopped`, or `failed` (for example, `workspace missing` or no containers found); clear stale transitional statuses left by a crash.
8. Start the telemetry collector, then the API server on `HOMESTEAD_API_ADDR`.
9. On `SIGINT`/`SIGTERM`: stop accepting requests, cancel the collector, unsubscribe all SSE clients, wait up to 30s for in-flight compose operations, shut down mDNS and the proxy, exit.

---

## 6. Verification & Definition of Done

Run on the native Linux machine, with a second device on the same LAN.

**Security**
- [ ] Startup fails for `HOMESTEAD_DOCKER_HOST` values using `unix://` or a non-loopback host; with the proxy stopped, the manager starts in degraded mode and the UI shows the banner; compose operations return `503`.
- [ ] From the second device: port `2375` and `127.0.0.1:8080` are unreachable; `curl -H 'Host: settings.<name>.local' http://<lan-ip>/api/system` returns `403`.
- [ ] `POST /api/apps` with `Content-Type: text/plain` → `415`; with a foreign `Origin` → `403`; with an unlisted `Host` → `403`.
- [ ] Each denied compose key (privileged, host network/pid/ipc, extra caps, devices, out-of-tree bind mount, docker.sock mount) returns `422` and creates nothing under the data dir.

**mDNS & routing**
- [ ] Clean state: `appliance.local` resolves from the second device (verify with `dig -p 5353 @224.0.0.251 appliance.local` and `avahi-resolve`, which avoid OS cache), returning the LAN IP and no Docker bridge addresses. Repeat with `avahi-daemon` running and stopped.
- [ ] Collision: with another device (or `avahi-publish -a -R appliance.local <ip>`) holding `appliance.local`, the manager claims `appliance-2.local`.
- [ ] Rename to `mycloud`: `mycloud.local` and `settings.mycloud.local` resolve with no process restart and `appliance.local` stops being answered (other devices may cache it for up to the 120s TTL).
- [ ] **Browser check:** on the dev machine, `http://settings.mycloud.local` loads the UI through the proxy; from the second device, `http://<app-domain>.local` loads the deployed app (not just `ping`).
- [ ] Editing an app's domain/port via `MdnsConfigModal` (for example `test-web` → `portal-test`) takes effect immediately with no container restart.

**Lifecycle & persistence**
- [ ] Deploy `nginx:alpine` + `redis:alpine`: `202` is returned immediately; status moves `deploying` → `running`. Killing the client mid-request (`curl --max-time 1`) does not interrupt the deploy.
- [ ] `make uat-up` creates a one-container Homestead app, a multi-container Homestead stack, an importable external Compose project, and a non-Compose external container; verify `make uat-status`, then clean up with `make uat-down`.
- [ ] A second operation on a busy app returns `409`.
- [ ] Stop → start → delete: the confirm dialog appears; afterward `docker ps -a` and `docker volume ls` show zero leftover artifacts. If `down` is forced to fail, the workspace and state remain and the stack shows `failed`.
- [ ] Restart the manager (and reboot the machine): state, hostnames, routes, and stack statuses are restored and reconciled.

**Telemetry**
- [ ] Running and stopped containers from all Docker origins appear and are marked as Homestead-managed or foreign; Import is offered only for foreign containers with a valid accessible Compose source.
- [ ] Killing the Go process shows the disconnected indicator; the UI reconnects with backoff after restart.

**Quality gate (all in CI)**
- [ ] `tsc --noEmit`, ESLint, Prettier check, Vitest, `golangci-lint`, and `go test -race ./...` all pass.
- [ ] Required tests from the style guide exist: every type guard and form validator, every denied compose key, `MDNSRegistry` and `SSEBroker` under concurrency, and modal dismissal paths.

---

## 7. Known Risks (carried into Phase 2)

- **No authentication.** Mitigated in Phase 1 by loopback-only admin (Decision 3); remote admin must wait for auth.
- **Multi-label mDNS names** (`settings.<name>.local`) resolve unevenly across clients (some Android and Windows setups); test on your real devices and have a fallback ready.
- **Port 80 requires a capability** (`setcap`) or a different `HOMESTEAD_PROXY_ADDR` in development.
- **Compose `ports` entries may only publish the configured TCP port on `127.0.0.1`**; the built-in Host-header proxy remains the LAN-facing route to an app.
