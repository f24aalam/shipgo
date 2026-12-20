# Deploy a static website

ShipGo supports pre-built static sites (Jaspr static mode, Astro, Vite, Hugo and
other generators). Build in CI; the server does not need the build toolchain.
No application systemd unit or restart permission is needed. Nginx or another
web server must already be running.

## Build, sign and publish

After building, package the **contents** of the public output directory, not
the directory itself. The root must contain a nonempty `index.html`.

```sh
tar -czf website.tar.gz -C build/jaspr .
SHIPGO_SIGNING_SEED="$(cat "$HOME/website.seed")" \
  shipgo sign example/website v1.0.0 website.tar.gz
```

Use [a separate signing key](setup.md#sign-your-release) and publish both
`website.tar.gz` and `website.tar.gz.sig` to a stable GitHub Release. Never
include secrets, private build metadata or other non-public files in the site.
The existing release-published webhook works unchanged. Use CI to build and
publish a new increasing stable version for each desired deployment.

Only regular files and directories are accepted, with a 256 MiB download limit,
512 MiB decompressed tar limit and 20,000 entry/path limit. Links, special files,
unsafe paths, duplicate entries and malformed archives are rejected. Extracted
files have mode 0644 and directories 0755. ShipGo retains the signed archive to
verify the extracted files again before activation or rollback.

## Configure ShipGo and Nginx

Copy [examples/static.json](../examples/static.json) to
`/etc/shipgo/website.json`, replacing the repository, ID and public key.
Set `Mode` to `static`; omit `Unit`. The existing default (omitted Mode or
`binary`) still requires a systemd service. Keep the app root writable only by
the deployment account and readable/traversable by the web server.

```sh
sudo install -d -o shipgo -g shipgo -m 0755 /var/lib/shipgo/website
```

Point the web server at **current/site**, not current (which contains the
archive and signature). Add the same root and location rules to your existing
public HTTPS virtual host. The loopback-only server provides a direct
origin health check, avoiding CDN cache and redirects:

```nginx
server {
    listen 127.0.0.1:18090;
    server_name localhost;
    root /var/lib/shipgo/website/current/site;
    index index.html;
    location / {
        try_files $uri $uri/ =404;
    }
    location ~ /\. {
        deny all;
    }
}
```

For a single-page application, you may instead use an appropriate fallback
in the public virtual host. Retain direct file serving on the health endpoint.
Ensure Nginx can traverse the app root. Test and reload Nginx once after its
configuration is changed; subsequent ShipGo deployments need no reload.

Deploy with the normal commands (in the deployment user's environment, with a
GitHub token for private repositories):

```sh
shipgo deploy /etc/shipgo/website.json
shipgo status /etc/shipgo/website.json
shipgo rollback /etc/shipgo/website.json
```

Start a separate webhook receiver using the existing [systemd example](../examples/shipgo.service)
with the website config, its own environment file, writable app root and
its own loopback Listen port. Configure the HTTPS webhook reverse proxy and
GitHub Releases event using [the normal webhook setup](setup.md#webhook).
Use a different webhook secret for each repository.

ShipGo verifies and extracts before switching the release symlink atomically.
If an activation fails its health check, it restores the previous verified
release. If the first deployment fails, it removes the managed symlink.
When migrating an existing manually deployed site, keep its public root
unchanged until the first managed release passes the loopback check. Keep
the original site available as a fallback until the public cutover passes.
Rollback and recovery do not replay hooks; static hooks use absolute executables
and can reference `{release}/site`.

A successful root health check does not validate every website page or asset;
add application-specific smoke tests in CI or an after-deploy hook as needed.
