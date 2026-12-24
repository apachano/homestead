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
# or /releases/download/beta/manager-release-beta.json (beta).
# HOMESTEAD_UPDATE_MANIFEST_URL=https://github.com/apachano/homestead/releases/latest/download/manager-release.json
HOMESTEAD_UPDATE_CHECK_INTERVAL=6h
```

Versioning uses strict semver: current baseline is `0.0.0`, first release is `v0.1.0` (and prerelease tags such as `v0.1.0-beta.1` automatically publish to the `beta` channel).

Emergency CLI commands on the host:

```bash
sudo /usr/local/sbin/homestead-updater -status
sudo /usr/local/sbin/homestead-updater -check
sudo /usr/local/sbin/homestead-updater -rollback
sudo /usr/local/sbin/homestead-updater -install-local /path/to/homestead-manager -local-version 0.1.0
```
The proxy container is started by `docker compose` and remains loopback-only on
`127.0.0.1:2375`; Docker application containers are never used to run the manager.
The administration UI is available at `appliance.local` before setup and
`settings.<server-name>.local` after setup, as well as the host's private LAN IP.
These administration routes accept connections only from the server itself or
clients on the same private subnet as a non-container host interface. They do
not require authentication, so use them only on a trusted LAN.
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
