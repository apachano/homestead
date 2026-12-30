# Homestead Manager

Homestead Manager is a self-hosted web dashboard for managing Docker Compose
applications on a Linux home server. It is designed to cater to non-technical
audiences enabling anybody to safely run a home server without the usual
experience required while also allowing flexibility for experienced hosters.

## How it works

The manager runs as a native host process on loopback `127.0.0.1:8080`, serving
the embedded SolidJS/TypeScript web UI and API. It embeds an RFC 6762 IPv4 mDNS
responder (UDP `:5353`, hot-reloaded on server rename and app changes) and
communicates with Docker strictly through a loopback `docker-socket-proxy`
container at `127.0.0.1:2375` — never mounting the Docker socket.

Core infrastructure services managed via Docker Compose (with
`io.appliance.managed="true"`, `no-new-privileges:true`, and zero
`docker.sock` mount):

- **Caddy (`homestead-caddy`, `caddy:2.10-alpine`)** — file-based reverse proxy
  owning `:80`/`:443` with local HTTPS (`tls internal`), routing
  `https://<server>.local` to Manager and keeping apps isolated on
  `https://<app>.local`.
- **Rauthy (`homestead-rauthy`, `ghcr.io/sebadob/rauthy:0.38.5`)** — standalone
  OIDC, Passkey, and SSO provider running at `https://rauthy.local` with built-in
  Admin (`/auth/v1/admin`) and Account (`/auth/v1/account`) UIs. Prepared from
  the shared Marketplace-style bundle format (`backend/internal/core/catalog/`)
  with declarative `bootstrap/clients.json` and `bootstrap/groups.json`.

Authentication is intentionally decoupled:
- When SSO (`rauthy` or external OIDC) is active, Homestead Manager authenticates
  via standard **OIDC Authorization Code + PKCE (`S256`)** with **zero** shared
  cookies across `.local` domains, plus a reusable one-time break-glass
  **recovery code** (`XXXX-XXXX-XXXX-XXXX`, Argon2id-hashed in `0600 auth.json`)
  that works even if Docker, Caddy, or Rauthy are stopped.
- When SSO is off (`none`), `auth.json` stores a single local admin password.
- `homestead-manager -reset-auth` over SSH always remains available for host
  recovery.

## Current status

The current implementation (`v0.4.0`) includes:

- **Security & Core:** `Safe Mode` (default ON on fresh installs, protects
  managed core containers from accidental deletion), managed Caddy HTTPS + `/ca`
  root certificate download and OS trust guide (iOS, Android, macOS, Windows,
  Linux), embedded RFC 6762 mDNS responder (`<server>.local` and `rauthy.local`),
  standalone Rauthy OIDC SSO with declarative client bootstrapping, one-time
  break-glass recovery code (with modal regeneration), segmented Reverse Proxy
  (**Default / Fallback / Self-Managed**) and Household SSO
  (**Default / Self-Managed / Off**) controls with Pause/Delete prompts, and
  Option A LAN recovery listener (`:8080`) + opportunistic `:80` watchdog.
- **Navigation & Settings:** path-based navigation on `<server>.local` (default
  `homestead.local`; legacy `settings.<server>.local` redirects `302`; apps stay
  isolated on `<app>.local`), Discord-style **Settings** (**Server Name**,
  **Theme**, **Updates**, **Security & Core**, **Network & Access**, **System
  Info**), and schema v3 `state.json` persistence.
- **Container & App Lifecycle:** Compose deploy/start/stop/restart/update/delete,
  Marketplace installs & upgrades with rollback, unified details/Compose/logs
  modal, foreign container discovery & import, and a deny-by-default Compose
  policy.
- **Self-Updates:** Ed25519-signed `homestead-updater` helper with automatic
  health-check rollback.

This is an early implementation, not yet the complete Phase 1 feature set.
Marketplace entries are loaded from a local JSON catalog and installed through
the same Compose validation used for manual deployments. Published app ports are
restricted to explicit `127.0.0.1` bindings so Homestead can proxy app traffic
without exposing container ports directly to the LAN. See the
[implementation plan](Plan.md) for intended behavior and remaining milestones.

## Getting started

For prerequisites, native installation, systemd setup, and local testing, see
[Deployment](DEPLOYMENT.md). Common project commands are documented in
[Makefile](Makefile); run `make help` to list them.

Useful checks:

- `make build` builds the frontend and native Go binary.
- `make test` runs Go race tests and frontend tests.
- `make pre-commit` runs type-checking, linting, and tests.
- `make deploy` starts the loopback-bound Docker socket proxy.
- `make uat-up` creates two Homestead-managed examples, a valid external Compose
  project, and an external container without Compose metadata.
- `make uat-status` lists those examples in the container inventory;
  `make uat-down` removes them.

The UAT commands require the manager and Docker socket proxy to be running.
They use `alpine:3.23` and only create resources named `uat-*` or
`homestead-uat-*`. If you import the compatible UAT project, its saved
Homestead import record is intentionally retained after `make uat-down`; each
`make uat-up` uses a fresh Compose project name for repeatable import checks.

The approved marketplace catalog is stored at
`/etc/homestead/marketplace.json` after installation. Edit that file and restart
the manager to change the available apps. `marketplace/catalog.json` is the
repository's starter catalog.

## Project documentation

- [Deployment guide](DEPLOYMENT.md) — build and install on a Linux host.
- [Implementation plan](Plan.md) — architecture, API contracts, milestones, and verification criteria.
- [Style guide](STYLE_GUIDE.md) — frontend and backend conventions.

## License

Licensed under the [Apache License 2.0](LICENSE).
