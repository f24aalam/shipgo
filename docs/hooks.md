# Deployment hooks

Add an optional `hooks` object to your [app configuration](../examples/demo.json). Existing configurations keep working unchanged. This feature requires a build containing hooks. The v0.1.0 binary cannot read these settings.

For an app that implements `migrate up`, add this field alongside `Repository` and `Unit` in the JSON file.

```json
{
  "hooks": {
    "before_deploy": {
      "command": ["{release}/app", "migrate", "up"],
      "user": "demo",
      "environment_file": "/etc/demo/migrations.env",
      "timeout": "2m"
    }
  }
}
```

Replace the user, file and arguments with your application's settings. Keep the config and release tree writable only by the deployment account. Give the app user permission to traverse the release directories and execute the binary.

| Hook | When it runs | If it fails |
|---|---|---|
| `before_deploy` | After signature verification, while the old service is running | Stops before switching or restarting the service |
| `after_deploy` | After the new service passes its health check, before saving success | Attempts to restore the previous binary |
| `on_failure` | On deployment errors after staging, following any attempted recovery | Reports both errors and stops |

All three accept the same fields. Hooks run under the deployment lock for CLI, timer and webhook deployments. Checks, unchanged releases, failed downloads, invalid signatures, manual rollbacks and recovery do not invoke them. On first activation failure, there is no previous managed binary to restore.

## Commands and permissions

- Use an array of literal arguments. The executable must be an absolute path or `{release}/app`. Static mode requires an absolute executable (there is no `{release}/app`); its extracted website is at `{release}/site`. ShipGo substitutes `{release}` in each argument and runs the command in the candidate directory, including for failure hooks. There is no implicit shell.
- When ShipGo runs as root, specify a non-root user for every hook. ShipGo switches to that user's UID and primary group and drops supplementary groups. Unprivileged installations run hooks as the deployment account.
- The environment starts with a fixed PATH and the candidate's `SHIPGO_VERSION`, `SHIPGO_RELEASE` and `SHIPGO_HOOK`. ShipGo does not forward its own tokens or environment.
- Optionally supply an absolute `environment_file` path. Use one `KEY=value` per line. Blank lines and full-line comments are ignored. Matching outer quotes are removed. Shell expansion, multiline values, PATH overrides and SHIPGO_ keys are unsupported. Give each hook only the credentials it needs.
- Timeout defaults to five minutes. Use a positive Go duration such as `30s`. On timeout ShipGo kills the process group. Keep hooks in the foreground. Exit zero for success. ShipGo records failures without copying command output into deployment logs.

## Database migrations

Use repeatable, backward-compatible migrations. The old service may still receive requests while migrations run, and retries can run the same hook again. A binary rollback leaves database changes in place. Use your migration tool's locking and recovery mechanisms. If state shows `Pending` after an interruption, inspect the database and service before running `shipgo recover`.
