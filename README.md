# ShipGo

[![CI](https://github.com/f24aalam/shipgo/actions/workflows/ci.yml/badge.svg)](https://github.com/f24aalam/shipgo/actions/workflows/ci.yml)

Deploy a signed binary from GitHub Releases to your Linux server. ShipGo verifies the signature, restarts your systemd service, and checks that your app is healthy. If the update fails, it tries to restore the previous version.

## Install

Run this on Linux (AMD64 or ARM64).

```sh
curl -fsSL https://raw.githubusercontent.com/f24aalam/shipgo/main/install.sh | sh
```

[Install without sudo or choose a version](docs/setup.md#install)

## Deploy

First, [sign your release and configure your server](docs/setup.md#sign-your-release). Then run these commands as the deployment user.

```sh
shipgo deploy /etc/shipgo/demo.json
shipgo status /etc/shipgo/demo.json
```

Want automatic deployments? [Set up a GitHub webhook or a systemd timer](docs/setup.md#triggers).

[Deployment hooks](docs/hooks.md) · [Rollback and recovery](docs/setup.md#deploy-commands) · [Build and test locally](docs/development.md) · [MIT license](LICENSE)
