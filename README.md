# Homestead Manager

Homestead Manager is a self-hosted web dashboard for managing Docker Compose
applications on a Linux home server. It is designed to cater to non-technical
audiences enabling anybody to safely run a home server without the usual
experience required while also allowing flexibility for experienced hosters.

## How it works

The manager runs as a native host process. It serves
the web interface and API, and is intended to own the host's HTTP and mDNS
listeners. The only Homestead component running in Docker is a
`docker-socket-proxy` container, exposed to the host on loopback at
`127.0.0.1:2375`. The manager communicates with Docker through that proxy rather
than mounting the Docker socket.

The web application is built with SolidJS and TypeScript and embedded in the Go
binary. Application lifecycle operations use the Docker Compose CLI. State is
stored in the configured data directory on the host.

## Current status

The current implementation includes the dashboard, path-based navigation on
`<server>.local` (default `homestead.local`; installed apps remain isolated on
`<app>.local`), a categorized **Settings** page (server rename with inline URL
confirmation, persisted dark/light theme, release channel, live update check
intervals, banner toggle, and read-only network/system info), a Go API with
schema v2 `state.json` persistence, structured JSON logging, Compose lifecycle
operations (deploy, start/stop/restart, image refresh updates, Marketplace
upgrades with rollback, and delete with ownership disclosures), and a
deny-by-default Compose policy. The dashboard also discovers running and
stopped Docker containers from any origin; foreign containers can be started,
stopped, restarted, inspected, or explicitly imported. Selecting any app or
container opens a unified details modal with configuration/details, Compose
view/editor, and container-filterable logs. The socket proxy, native manager
build, and Ed25519-signed self-updater can be tested locally.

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
