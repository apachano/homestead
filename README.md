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

The current implementation includes the dashboard, server naming and app
management UI, a Go API, persistent state, Compose lifecycle operations, and a
deny-by-default Compose policy. The socket proxy and native manager build can be
tested locally.

This is an early implementation, not yet the complete Phase 1 feature set.
Dynamic mDNS announcements and live Docker telemetry are not implemented. App
host-port publication is currently rejected by policy, so end-to-end application
HTTP routing is not ready to test. See the [implementation plan](Plan.md) for
intended behavior and remaining milestones.

## Getting started

For prerequisites, native installation, systemd setup, and local testing, see
[Deployment](DEPLOYMENT.md). Common project commands are documented in
[Makefile](Makefile); run `make help` to list them.

Useful checks:

- `make build` builds the frontend and native Go binary.
- `make test` runs Go race tests and frontend tests.
- `make pre-commit` runs type-checking, linting, and tests.
- `make deploy` starts the loopback-bound Docker socket proxy.

## Project documentation

- [Deployment guide](DEPLOYMENT.md) — build and install on a Linux host.
- [Implementation plan](Plan.md) — architecture, API contracts, milestones, and verification criteria.
- [Style guide](STYLE_GUIDE.md) — frontend and backend conventions.

## License

Licensed under the [Apache License 2.0](LICENSE).
