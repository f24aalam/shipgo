# ShipGo

[![CI](https://github.com/f24aalam/shipgo/actions/workflows/ci.yml/badge.svg)](https://github.com/f24aalam/shipgo/actions/workflows/ci.yml)

ShipGo deploys a signed, single-file Linux binary from the latest stable GitHub Release.

It is deliberately small: no agent, no database, no build step. The CLI, the webhook receiver and the timer all use the same deployment path.

```text
GitHub Release
  ├── app-linux-amd64
  └── app-linux-amd64.sig
          │
          ▼
      shipgo deploy
          ├── verify Ed25519 signature
          ├── stage the release
          ├── switch the current symlink
          ├── restart the systemd unit
          └── check the health endpoint
```

If activation fails, ShipGo restores the previous release.

## Install

On Linux AMD64 or ARM64, install the latest ShipGo CLI or update an existing installation:

```sh
curl -fsSL https://raw.githubusercontent.com/f24aalam/shipgo/main/install.sh | sh
command -v shipgo
```

The installer downloads the matching binary from [GitHub Releases](https://github.com/f24aalam/shipgo/releases) and checks it against the release's `SHA256SUMS` before replacing the executable. It uses `sudo` only to write to `/usr/local/bin` when needed. It leaves your services and configuration unchanged. You need curl, awk and standard Linux utilities including GNU coreutils.

For a user-only install without sudo:

```sh
curl -fsSL https://raw.githubusercontent.com/f24aalam/shipgo/main/install.sh | SHIPGO_INSTALL_DIR="$HOME/.local/bin" sh
export PATH="$HOME/.local/bin:$PATH"
```

To review the script first and select a specific binary version:

```sh
curl -fsSL https://raw.githubusercontent.com/f24aalam/shipgo/main/install.sh -o install.sh
less install.sh
SHIPGO_VERSION=v0.1.0 sh install.sh
```

The checksum detects download errors. It comes from the same release as the binary. ShipGo verifies your application's releases separately with Ed25519.

Continue with [server setup](#server-setup) to configure deployments.

## Build and test from source

From the repository root:

```bash
go test -race ./...
go vet ./...
CGO_ENABLED=0 go build -trimpath -o shipgo .
```

For a hands-on run without GitHub, root or a VPS, use the manual sandbox:

```bash
./scripts/manual-test.sh          # full scripted run
./scripts/manual-test.sh --shell  # interactive shell
./scripts/manual-test.sh --keep   # keep the temp directory
```

The sandbox uses a fake GitHub API, a fake health endpoint and a fake systemctl. It builds with the `manual` tag, which only adds `SHIPGO_API` and `SHIPGO_SYSTEMCTL` overrides. Normal builds ignore both variables.

### ShipGo release builds

Push a version tag to build and publish ShipGo itself:

```bash
git tag v0.1.0
git push origin v0.1.0
```

CI builds Linux binaries for `amd64` and `arm64`, adds `SHA256SUMS`, and publishes a GitHub release.

## Release workflow

### 1. Create a signing key once

```bash
shipgo keygen "$HOME/demo.seed"
```

Keep the seed file private. Put the printed public key in the server config.

### 2. Sign the binary

```bash
SHIPGO_SIGNING_SEED="$(cat "$HOME/demo.seed")" \
  shipgo sign example/demo-api v1.0.0 demo-api-linux-amd64
```

Use a separate key per application. Never put the signing seed on the server.

### 3. Publish the release

Upload both files to a **draft** GitHub release:

- `demo-api-linux-amd64`
- `demo-api-linux-amd64.sig`

Publish the release as latest only after both uploads finish.

Use increasing, immutable tags like `v1.0.0`, `v1.0.1`, `v1.0.2`. Only plain binaries up to 256 MiB are supported.

> ShipGo listens for the GitHub Release `published` event, not `push`. If you deploy on every push to `main`, have CI create a new stable release after each push.

## Server setup

1. [Install ShipGo](#install) at `/usr/local/bin/shipgo` to use the example systemd units.
2. Create an unprivileged `shipgo` user and an empty app directory, for example `/var/lib/shipgo/demo-api`, owned by that user with mode `0755`.
3. Copy `examples/demo.json` to `/etc/shipgo/demo.json` and update the repository ID, artifact name, root, unit, health URL and public key.
4. Point the app's systemd `ExecStart` at the managed symlink:

   ```ini
   ExecStart=/var/lib/shipgo/demo-api/current/app
   ```

5. Give `shipgo` permission to restart and stop only that unit through systemd/Polkit. No privilege policy is installed automatically.
6. Create `/etc/shipgo/demo.env` as a root-only file:

   ```bash
   SHIPGO_WEBHOOK_SECRET=at-least-32-random-characters
   # SHIPGO_TOKEN=...  # only needed for private repos
   ```

Run the app as a separate user. Keep its working data and environment outside the release directory, and never run it as root or let it write to its release tree.

## Deploy commands

```bash
cfg=/etc/shipgo/demo.json

shipgo check "$cfg"     # is a newer release available?
shipgo deploy "$cfg"    # download, verify, activate
shipgo status "$cfg"    # show current state
shipgo history "$cfg"   # show past attempts
shipgo rollback "$cfg"  # go back one release
shipgo recover "$cfg"   # repair an interrupted deployment
```

| Command | What it does |
|---|---|
| `check` | Reads release metadata and reports whether a newer version exists. |
| `deploy` | Downloads, verifies, stages, switches the symlink, restarts the unit and health-checks it. |
| `status` | Prints `Current`, `Previous`, `Highest` and `Pending` from `state.json`. |
| `history` | Prints the local deployment log. |
| `rollback` | Activates `Previous`. Rollback is one level deep. |
| `recover` | Restores the last recorded state when `Pending` is set. |

If the health check fails, ShipGo tries to restore the previous release. On a failed first deploy, it stops the unit and removes the managed link.

After a rollback, publish a higher version to resume upgrades.

## Triggers

### Webhook

Review `examples/shipgo.service` and `examples/nginx.conf`.

- `serve` binds only to loopback.
- Put HTTPS and rate limiting in front of it.
- Configure a GitHub **Releases** webhook to send JSON to:

  ```text
  https://deploy.example.com/webhooks/github/demo-api
  ```

- Use the same secret as `SHIPGO_WEBHOOK_SECRET`.

ShipGo verifies the HMAC, repository name and ID, event and stable release tag. It then queues a fresh latest-release check. The webhook payload is never trusted as a download URL.

A `202` response means the event was accepted, not that deployment succeeded.

### Timer

Review `examples/shipgo-poll.service` and `examples/shipgo-poll.timer`.

The timer runs `deploy` every 30 minutes. Use it alongside the webhook to recover from missed events.

## Good to know

- Health checks run up to five times. If your app takes longer to start, increase the retry window in `deploy.go`.
- State and history are local files under the app root.
- There is no automatic pruning. Keep at least the current, previous and pending releases.
- There is no migration runner, database rollback or zero-downtime switch.
- An existing unmanaged binary is not backed up automatically. Prepare a fallback before cutover.
- `Pending` usually means an interrupted deployment. Inspect the service, then run `shipgo recover`.
- The lock and `Highest` version prevent duplicate or downgrade deployments.

## License

MIT. See [LICENSE](LICENSE).
