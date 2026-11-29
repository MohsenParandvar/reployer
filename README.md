# Reployer

Lightweight Docker Compose deployment and auto-redeploy tool written in Go.

Reployer automatically checks for new container image versions and redeploys your Docker Compose services with minimal configuration.

---

## Requirements

- Docker Engine with the `docker compose` plugin installed on the host
- A Docker Compose file per service (referenced from the config)

---

## Features

- Automatic redeploy on image updates
- Lightweight and simple
- Daemon mode support
- YAML-based configuration with validation
- Docker Compose integration
- Manual service update support
- Graceful shutdown on `Ctrl+C` / `SIGTERM`

---

# Quick Start

## Create Configuration

Create a `config.yml` file:

```yaml
interval_seconds: 10

services:
  - name: web
    image: nginx
    deployer: compose
    update_policy: update

    spec:
      file: configs/docker-compose-example.yml
```

> The service `name` must match the service key in the compose file — here
> `web` is the key used in `configs/docker-compose-example.yml`.

### Service fields

| Field | Description |
|---|---|
| `name` | Service name; must be non-empty, unique, and match the service key in the compose file |
| `image` | Image reference checked against the registry |
| `deployer` | Deployment mechanism; only `compose` is supported |
| `update_policy` | What to do when a newer image is found; only `update` is supported and it must be set explicitly (an empty value is rejected) |
| `spec.file` | Path to the compose file; must not be empty and must exist. Relative paths are resolved against the directory where reployer is started, so use absolute paths for a systemd/Docker setup. |
| `rollback.enabled` | **Monitoring only / not implemented yet.** When `true`, reployer reports the container status after a manual deploy; it does not roll back |
| `rollback.timeout` | Reserved for the future rollback feature; currently unused |

### Configuration validation

The config is decoded strictly and fully validated at startup; reployer
exits with code `1` and reports **all** problems at once (with the service
index/name in each message) when anything is wrong:

- unknown/typo'd YAML keys are rejected
- `interval_seconds` must be > 0; when omitted it defaults to **60**
  seconds (explicit values ≤ 0 are rejected)
- every service needs a non-empty, unique `name`
- `deployer` must be `compose`
- `update_policy` must be explicitly `update`
- `spec.file` must be non-empty and the file must exist

---

## Run in Daemon Mode

Daemon mode continuously checks for new image versions in the registry.

```bash
./reployer -daemon -config config.yml
```

When a new image is detected, Reployer automatically:

1. Pulls the latest image
2. Updates the Docker Compose deployment
3. Restarts the container

A service failure (missing image, registry error, ...) is logged and does
not stop the other services; only an unreachable Docker daemon aborts the
daemon. `Ctrl+C` / `SIGTERM` shuts the daemon down cleanly.

Private registry images work after `docker login` — reployer reads the same
credentials as the Docker CLI.

---

## Run in Update Mode

Update a specific service manually:

```bash
./reployer -config config.yml -update -service web
```

This command does NOT compare digests; it always runs `docker compose pull <service>` followed by `docker compose up -d <service>` (the container is only recreated if the image or the configuration changed).

---

---

## Change Image Tag and Update

You can also change the image tag before updating:

```bash
./reployer -config config.yml -update -service web -tag latest
```

This command:

1. Rewrites the service's `image` tag in the compose file (e.g. `nginx:1.25`
   becomes `nginx:latest`; a previous backup is kept next to the file as
   `<compose-file>.backup`)
2. Always runs `docker compose pull <service>` followed by `docker compose up -d <service>`

---

# Example Workflow

```text
Docker Registry
       ↓
Reployer checks image updates
       ↓
New image detected
       ↓
Docker Compose pulls latest image
       ↓
Container redeployed
```

---

# CLI Flags

| Flag | Description |
|---|---|
| `-config` | Configuration YAML file path (default `reployer.yml`) |
| `-daemon` | Run in daemon mode for automatic image updates |
| `-update` | Update a specific service |
| `-service` | Service name defined in config file (required with `-update`) |
| `-tag` | Set the service's image tag in the compose file before the update (e.g. `latest`) |

`-daemon` and `-update` are mutually exclusive; one of them is required.

---

# Exit Codes

| Code | Meaning |
|---|---|
| `0` | Success, including a clean shutdown via `Ctrl+C` / `SIGTERM` |
| `1` | Any failure: invalid flags, missing/invalid config, deploy errors, unreachable Docker daemon in daemon mode |

---

# Philosophy

Reployer focuses on simplicity.

- No Kubernetes
- No heavy orchestration
- No unnecessary dependencies
- Just simple Docker Compose deployments

---

# License

MIT
