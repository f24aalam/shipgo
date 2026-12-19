# Develop ShipGo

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

## Publish ShipGo

To publish ShipGo, push a new version tag. Replace the example with the next unused version.

```bash
git tag v0.1.1
git push origin v0.1.1
```

CI builds Linux binaries for `amd64` and `arm64`, adds `SHA256SUMS`, and publishes a GitHub release.
