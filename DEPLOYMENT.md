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

For development without privileged port 80:

```bash
make dev
```
