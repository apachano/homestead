# Deployment

## Native host deployment (required)

Homestead Manager must run directly on the Linux host. It binds host interfaces for
the port 80 reverse proxy and UDP mDNS discovery. The Docker daemon socket is never
mounted into the manager; only the loopback Docker API proxy runs in Docker.

Build Go and Node.js artifacts:

```bash
make build
```

Start the restricted Docker socket proxy:

```bash
make deploy
```

> **Trust boundary:** `docker-socket-proxy` binds unauthenticated on
> `127.0.0.1:2375` with `POST`, `CONTAINERS`, `IMAGES`, `NETWORKS`, and
> `VOLUMES` enabled so Homestead Manager can manage Compose stacks without
> mounting `/var/run/docker.sock`. Only run trusted local services/users on the
> host (or restrict local TCP access to `127.0.0.1:2375` via host firewall UID
> rules), because any local process reaching `:2375` bypasses Homestead's
> Compose policy checks.

Install as a system service (Debian versioned release layout + self-updater):

```bash
make install-debian
```

`make install` is an alias for `make install-debian` so the installed layout
always matches `deploy/homestead-manager.service`.

With `make install-debian`, Homestead Manager runs from
`/opt/homestead/current/homestead-manager` (symlinked into
`/opt/homestead/releases/<version>/`) with persistent state in
`/var/lib/homestead`. It listens on loopback API port `8080` and host port `80`.
The socket-activated `/usr/local/sbin/homestead-updater`
helper listens on `/run/homestead-updater/updater.sock` (`root:homestead`,
`0660`), verifies Ed25519-signed `manager-release.json` manifests, backs up
`state.json`, Compose files, and `marketplace.json` before each swap, restarts
only `homestead-manager.service` (leaving all containers and
`docker-socket-proxy` untouched), and automatically rolls back if `/api/health`
fails.

Optional overrides live in `/etc/homestead/update.conf`:

```bash
HOMESTEAD_UPDATE_ENABLED=true
HOMESTEAD_UPDATE_CHANNEL=stable # or beta
# Optional override; defaults to /releases/latest/download/manager-release.json (stable)
# or /releases/download/channel-beta/manager-release-beta.json (beta).
# HOMESTEAD_UPDATE_MANIFEST_URL=https://github.com/apachano/homestead/releases/latest/download/manager-release.json
HOMESTEAD_UPDATE_CHECK_INTERVAL=6h
```

Versioning uses strict semver (previous stable release is `v0.3.0`;
prerelease tags such as `v0.4.0-beta.1` automatically publish to the `beta`
channel).

> **Upgrade notes:**
> - **From `v0.2.0`:** Normal Manager updates replace only `homestead-manager`,
>   not the privileged helper binary. Refresh `/usr/local/sbin/homestead-updater`
>   once from the matching release tarball (or `make install-debian`) to pick up
>   updater socket and lifecycle fixes.
> - **From `v0.3.0` (`cosmos`) to `v0.4.0`:** Existing `state.json` files migrate
>   losslessly from schema v2 → v3 with `safe_mode: false`, `proxy_mode: "builtin"`,
>   and `auth_provider: "none"` (so ports `:80`/`:443` are **not** unexpectedly
>   swapped and Rauthy is **not** started during upgrade). Enable managed Caddy
>   HTTPS and Rauthy SSO together under **Settings → Security & Core** by
>   turning **Safe Mode** on. Fresh installs default to `safe_mode: true`,
>   `proxy_mode: "caddy"`, and `auth_provider: "rauthy"`.

### Local HTTPS (Caddy), Root CA Trust & mDNS

- **Caddy (`homestead-caddy`):** Runs with `network_mode: host`, owns `:80` and
  `:443`, redirects `http://` → `https://` (`302`), and issues local certs via
  `tls internal`. Config and persistent CA volumes live under
  `<DataDir>/core/`. Manual edits to `Caddyfile` automatically trigger
  `decoupled_reason: "drift"` so Homestead never overwrites your changes.
- **Device CA Trust (`/ca`):** Visit `https://<server>.local/ca` (accessible
  before signing in) or **Settings → Security & Core** to download
  `homestead-local-ca.crt` and follow per-OS steps for iOS, Android, macOS,
  Windows, and Linux.
- **Embedded mDNS:** Enabled by default (`HOMESTEAD_MDNS_ENABLED=true`). Set
  `HOMESTEAD_MDNS_INTERFACE` to pin a specific LAN interface if needed.

### Authentication, Recovery Code & Lockout Recovery

- **Fresh installs (`Safe Mode` ON):** Setup collects your admin email (default
  `admin@localhost`) and password, bootstraps Rauthy (`https://rauthy.local`)
  with the Argon2id hash (plaintext never touches disk or env vars), and shows a
  one-time break-glass **recovery code** (`XXXX-XXXX-XXXX-XXXX`, Argon2id-hashed
  in `0600` `<DataDir>/auth.json`).
- **Rauthy (`homestead-rauthy`, `ghcr.io/sebadob/rauthy:0.38.5`):** Standalone
  OIDC/Passkey/SSO provider at `https://rauthy.local` (Admin UI:
  `https://rauthy.local/auth/v1/admin`, Account:
  `https://rauthy.local/auth/v1/account`). Homestead authenticates via standard
  **OIDC Authorization Code + PKCE (`S256`)** using declarative
  `<DataDir>/core/rauthy/bootstrap/clients.json` with zero shared cookies.
  Users with the `rauthy_admin` role or `homestead-managers` group can manage
  Homestead.
- **External SSO:** Switch Household SSO to **Self-Managed** (with Safe Mode
  off) and configure `issuer_url`, `client_id`, and `client_secret` (optional
  legacy `forward_auth` fields are still supported for non-OIDC apps).
- **Local-only mode (`Off`):** `auth.json` stores a single local admin password
  instead of a recovery code.
- **LAN recovery failsafe:** In **Self-Managed** proxy mode (or if `:80` cannot
  be bound in **Fallback** mode), Manager automatically exposes a LAN-restricted
  recovery listener on the server's private IPv4 address(es) on `:8080`.
- **Regenerating recovery code:** Open **Settings → Security & Core → Recovery
  Code → Regenerate** (invalidates the previous code and signs out other
  sessions).
- **SSH lockout recovery:**

```bash
sudo homestead-manager -reset-auth
```

This clears `<DataDir>/auth.json`, revokes all sessions, and re-enables the
first-run password setup screen on next visit.

Emergency updater CLI commands on the host:

```bash
sudo /usr/local/sbin/homestead-updater -status
sudo /usr/local/sbin/homestead-updater -check
sudo /usr/local/sbin/homestead-updater -rollback
sudo /usr/local/sbin/homestead-updater -install-local /path/to/homestead-manager -local-version 0.4.0
```
The proxy container is started by `docker compose` and remains loopback-only on
`127.0.0.1:2375`; Docker application containers are never used to run the manager.
The administration UI is available directly at `<server-name>.local` (default
`homestead.local`) as well as the host's private LAN IP, while installed apps
remain isolated at `<app>.local`. Legacy `settings.<server-name>.local`
bookmarks redirect (`302`) to `<server-name>.local`. Deep links work directly
for `/marketplace`, `/marketplace/<id>`, `/settings/<category>`,
`/apps/<name>[/compose|/logs]`, `/containers/<id>[/compose|/logs]`, and
`/updates`.

Server identity, theme default, release channel, update check intervals
(`15m`–`30d`, or `off` for container digest checks), update banner
visibility, and `Safe Mode` are managed in **Settings** and persisted in
`state.json` (schema version `3`). Persisted UI settings override startup
defaults from `/etc/homestead/update.conf`; host-level bind addresses, Docker
proxy URL, and LAN allowlists remain read-only in the UI and are controlled
strictly on the host.
Administration routes require **both** LAN access (the server itself or clients
on the same private subnet as a non-container host interface) **and** a valid
local admin session cookie. When Caddy is enabled, `X-Real-IP` and
`X-Forwarded-Proto` are honored **only** when the direct peer is loopback.
By default, administration discovers only RFC 1918 IPv4 addresses on non-container
host interfaces. Set `HOMESTEAD_ADMIN_INTERFACE` to a comma-separated interface
name allowlist or `HOMESTEAD_ADMIN_SUBNETS` to a comma-separated CIDR allowlist
to explicitly control access. When either allowlist is set, it is enforced strictly
and IPv6 ULA networks are included only when explicitly listed by subnet. Interface
and subnet allowlists can be used together.
Approved marketplace entries are loaded from
`/etc/homestead/marketplace.json`. `make install` seeds this file only if it
doesn't already exist, so local catalog edits survive future installs. Edit the
JSON file and restart `homestead-manager` to publish catalog changes. Each entry
contains public listing details plus its app name, `.local` domain, host port,
and server-owned Compose template. Marketplace web apps may publish only their
configured TCP port on `127.0.0.1`; Homestead's host proxy routes the
corresponding `.local` hostname to that loopback port.

For development without privileged port 80:

```bash
make dev
```
