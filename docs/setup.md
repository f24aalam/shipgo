# Set up ShipGo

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

Use the examples below with your own repository, binary name and service. For an archive of pre-built HTML, CSS, JS and assets, see [static websites](static.md).

## Sign your release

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

Use increasing, immutable tags like `v1.0.0`, `v1.0.1`, `v1.0.2`. Binary assets and static gzip-compressed tar archives (in static mode) must be at most 256 MiB.

> ShipGo listens for the GitHub Release `published` event, not `push`. If you deploy on every push to `main`, have CI create a new stable release after each push.

## Server setup

1. [Install ShipGo](#install) at `/usr/local/bin/shipgo` to use the example systemd units.
2. Create an unprivileged `shipgo` user and an empty app directory, for example `/var/lib/shipgo/demo-api`, owned by that user with mode `0755`.
3. Copy [`examples/demo.json`](../examples/demo.json) to `/etc/shipgo/demo.json` and update the repository ID, artifact name, root, unit, health URL and public key.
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

Run these commands as the deployment user. For private repositories, set `SHIPGO_TOKEN` in that user’s environment.

```bash
cfg=/etc/shipgo/demo.json

shipgo check "$cfg"     # is a newer release available?
shipgo deploy "$cfg"    # download, verify, activate
shipgo status "$cfg"    # show current state
shipgo history "$cfg"   # show past attempts
shipgo rollback "$cfg"  # go back one release
shipgo recover "$cfg"   # repair an interrupted deployment
```

Rollback goes back one release. Use `recover` only when `status` shows a pending deployment.

If the health check fails, ShipGo tries to restore the previous release. On a failed first deploy, it stops the unit and removes the managed link.

After a rollback, publish a higher version to resume upgrades.

## Triggers

### Webhook

Review [`examples/shipgo.service`](../examples/shipgo.service) and [`examples/nginx.conf`](../examples/nginx.conf).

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

Review [`examples/shipgo-poll.service`](../examples/shipgo-poll.service) and [`examples/shipgo-poll.timer`](../examples/shipgo-poll.timer).

The timer runs `deploy` every 30 minutes. Use it alongside the webhook to recover from missed events.

## Good to know

- Health checks run up to five times. If your app takes longer to start, increase the retry window in `deploy.go`.
- State and history are local files under the app root.
- There is no automatic pruning. Keep at least the current, previous and pending releases.
- Use a [deployment hook](hooks.md) to run your application’s migrations. ShipGo does not reverse database changes or provide a zero-downtime switch.
- An existing unmanaged binary is not backed up automatically. Prepare a fallback before cutover.
- `Pending` usually means an interrupted deployment. Inspect the service, then run `shipgo recover`.
- The lock and `Highest` version prevent duplicate or downgrade deployments.
