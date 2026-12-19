# ShipGo — Linux deployment CLI (prototype)

ShipGo pulls a signed, single-file executable from the latest stable GitHub Release. A local CLI, a webhook and a timer share the same deployment path. The source uses Go 1.23+ with no external modules. Build it on Linux with the commands below.

## Try it offline

From the repository root, use a current patched Go toolchain.

    go test -race ./...
    go vet ./...
    CGO_ENABLED=0 go build -trimpath -o shipgo .

Tests use temporary directories, local HTTP servers and a simulated service manager. No GitHub account, VPS or root access is needed. The tests include a bad signature, an unsuccessful health check, failed restart, rollback, recovery and duplicate webhook notifications.

## Manual sandbox

For a hands-on run of the real CLI without GitHub, root or a VPS, use the manual harness. It builds the CLI with the `manual` build tag, which only adds two local overrides: `SHIPGO_API` for a loopback release server and `SHIPGO_SYSTEMCTL` for a stand-in service manager. The normal production build ignores both variables.

    ./scripts/manual-test.sh
    ./scripts/manual-test.sh --keep
    ./scripts/manual-test.sh --shell

The scripted run exercises check, deploy, duplicate deploy, status, history, rollback, automatic restore after an unhealthy release, automatic restore after a failed restart, recover, and a signed webhook delivered to `shipgo serve`. It uses a fake GitHub release API, a fake health endpoint and a fake systemctl; all state stays in a temporary directory. `--keep` preserves that directory for inspection. `--shell` sets up the same environment and opens an interactive shell with `shipgo`, `release` and `webhook` helpers on PATH, so you can drive each command yourself.

## Prepare a release

1. On a trusted workstation, run the following once. Keep the private seed outside the repository. Save the printed public key in the server configuration. Use a separate key per app.

        shipgo keygen "$HOME/demo.seed"

2. After testing and building your Linux executable, sign the exact file. In CI, supply SHIPGO_SIGNING_SEED only to a protected signing step using a trusted ShipGo build. Never give the key to pull requests. For a local rehearsal use this command.

        SHIPGO_SIGNING_SEED="$(cat "$HOME/demo.seed")" shipgo sign example/demo-api v1.0.0 demo-api-linux-amd64

3. Attach both demo-api-linux-amd64 and demo-api-linux-amd64.sig to a draft GitHub release. Publish as latest after both uploads finish. Use increasing, immutable vMAJOR.MINOR.PATCH tags. The detached Ed25519 signature binds the exact owner/repo, tag, asset basename and SHA-256 digest. Only plain binaries up to 256 MiB are supported.

## Stage on an isolated host first

Use a disposable test service before changing an existing VPS. No installer runs automatically.

* Install the binary at /usr/local/bin/shipgo. Create an unprivileged shipgo account and a dedicated empty /var/lib/shipgo/demo-api directory owned by it, mode 0755. Keep parent directories traversable and protected from writes by the application. Use separate accounts and directories for unrelated apps.
* Copy examples/demo.json to /etc/shipgo/demo.json, controlled by the administrator. Replace the public key and verify the repository ID, architecture, unit name and health URL. Run one configuration per application with a distinct loopback port. Use a separate service user for the deployed program. Its systemd ExecStart must point to /var/lib/shipgo/demo-api/current/app with any required arguments. Keep the application environment and working data outside the release directory. The application must never run as root or write to its release tree.
* Grant shipgo narrowly scoped permission through local systemd/Polkit policy to restart and stop just the configured unit. No privilege policy is installed by this package. Confirm the permission under the service account. The service manager command is /usr/bin/systemctl. An existing unmanaged binary is not automatically backed up. Prepare a separate fallback before cutover.
* Create /etc/shipgo/demo.env as a root-only file for systemd. Set SHIPGO_WEBHOOK_SECRET to a unique random value of at least 32 characters for serve. For a private repo include SHIPGO_TOKEN with read access to repository contents. CLI invocations need the variables in their own environment. Never place the signing seed on the VPS.

## Operate

Run commands as the deployment user. The examples assume shipgo is on PATH.

    cfg=/etc/shipgo/demo.json
    shipgo check "$cfg"
    shipgo deploy "$cfg"
    shipgo status "$cfg"
    shipgo history "$cfg"
    shipgo rollback "$cfg"

Check only reads release metadata and reports whether a newer version exists. Deploy stages and verifies the binary, replaces the current symlink atomically, restarts the unit and checks for HTTP 200 up to five times. Expect a brief restart interruption. If activation fails, ShipGo attempts to restore the previous version and verifies its health. On first activation failure it stops the unit and removes the managed link. Manual rollback is one level deep. After rollback, publish a higher version to resume upgrades. Failed attempts may retry on the next trigger.

If state shows Pending after an interruption, inspect the service and run shipgo recover with the same config to restore the last recorded state. State and activation history are local files. Check the service journal for download and verification errors. Disk retention is manual. Keep active, previous and pending releases. There is no migration runner, automatic pruning, database rollback or zero-downtime traffic switch in this build.

## Choose triggers

For webhooks, review examples/shipgo.service and examples/nginx.conf. Serve binds only to loopback. Configure HTTPS and rate limiting at the proxy. Set GitHub's Releases webhook to send JSON to https://deploy.example.com/webhooks/github/demo-api with the matching secret. ShipGo checks the raw body HMAC, repository name and ID, event and stable release metadata. An accepted event queues a fresh latest-release check. It never selects an executable URL from the payload. Pending requests coalesce in memory. Replays may cause extra checks. The lock and highest successful version prevent duplicate activation. A 202 response does not confirm a successful deployment.

For polling, review examples/shipgo-poll.service and examples/shipgo-poll.timer. Install the selected units in /etc/systemd/system, reload systemd and enable the receiver, the timer or both. The timer invokes deploy every 30 minutes after its initial delay. Polling can recover missed notifications. The GitHub release workflow, TLS, credentials and VPS configuration are separate setup steps.
