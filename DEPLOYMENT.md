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

Install as a system service:

```bash
make install
```

The service runs `/opt/homestead/homestead-manager` with persistent state in
`/var/lib/homestead`. It listens on loopback API port `8080` and host port `80`.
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
