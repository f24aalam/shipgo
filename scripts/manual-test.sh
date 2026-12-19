#!/usr/bin/env bash
# Local, rootless rehearsal for ShipGo. It builds the CLI with the "manual"
# build tag, serves fake GitHub releases, and uses a fake systemctl so the real
# deploy/rollback/recover/serve paths can be exercised on a workstation.
set -euo pipefail

REPO_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
MODE=scenario
KEEP=0

usage() {
  cat <<'EOF'
Usage: scripts/manual-test.sh [--shell] [--keep]

  --shell   set up the sandbox, then open an interactive shell with the CLI and
            helper commands on PATH. The sandbox is kept.
  --keep    keep the sandbox after the scripted scenario (also kept on failure).

The scripted scenario checks: check, deploy, duplicate deploy, status, history,
rollback, health failure with automatic restore, restart failure with automatic
restore, recover, and a signed webhook delivered to "shipgo serve".
EOF
}

for arg in "$@"; do
  case "$arg" in
    --shell) MODE=shell ;;
    --keep) KEEP=1 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $arg" >&2; usage >&2; exit 2 ;;
  esac
done

need() {
  command -v "$1" >/dev/null 2>&1 || {
    echo "missing required command: $1" >&2
    exit 1
  }
}
need go
need python3
need curl

pick_ports() {
  python3 - <<'PY'
import socket
sockets, ports = [], []
try:
    for _ in range(3):
        s = socket.socket()
        s.bind(("127.0.0.1", 0))
        sockets.append(s)
        ports.append(s.getsockname()[1])
    print(*ports)
finally:
    for s in sockets:
        s.close()
PY
}

read -r API_PORT HEALTH_PORT SERVE_PORT < <(pick_ports)
if [ -z "${API_PORT:-}" ] || [ -z "${HEALTH_PORT:-}" ] || [ -z "${SERVE_PORT:-}" ]; then
  echo "could not allocate loopback ports" >&2
  exit 1
fi

SANDBOX=$(mktemp -d "${TMPDIR:-/tmp}/shipgo-manual.XXXXXX")
BIN="$SANDBOX/bin/shipgo"
ASSETS="$SANDBOX/assets"
TAGFILE="$SANDBOX/latest-tag"
ROOT="$SANDBOX/root"
CONFIG="$SANDBOX/config.json"
SEED="$SANDBOX/demo.seed"
FAKE_SYSTEMCTL="$SANDBOX/systemctl"
SERVER_PID=""
SERVE_PID=""

cleanup() {
  status=$?
  if [ -n "${SERVE_PID:-}" ] && kill -0 "$SERVE_PID" 2>/dev/null; then
    kill "$SERVE_PID" 2>/dev/null || true
    wait "$SERVE_PID" 2>/dev/null || true
  fi
  if [ -n "${SERVER_PID:-}" ] && kill -0 "$SERVER_PID" 2>/dev/null; then
    kill "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  if [ "$KEEP" -eq 0 ] && [ "$status" -eq 0 ]; then
    rm -rf "$SANDBOX"
  else
    echo
    echo "Sandbox kept at: $SANDBOX"
  fi
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

mkdir -p "$SANDBOX/bin" "$ASSETS"

echo "==> building manual CLI"
(cd "$REPO_ROOT" && CGO_ENABLED=0 go build -trimpath -tags manual -o "$BIN" .)

echo "==> generating signing key"
PUB=$("$BIN" keygen "$SEED")

cat > "$SANDBOX/bin/release" <<'EOF'
#!/bin/sh
set -eu
: "${SHIPGO_MANUAL_ASSETS:?}" "${SHIPGO_MANUAL_SEED:?}" "${SHIPGO_MANUAL_TAGFILE:?}" "${SHIPGO_MANUAL_BIN:?}"
tag=${1:?usage: release vX.Y.Z}
dir="$SHIPGO_MANUAL_ASSETS/$tag"
mkdir -p "$dir"
printf '#!/bin/sh\necho "demo app %s"\n' "$tag" > "$dir/demo-api-linux-amd64"
chmod 0755 "$dir/demo-api-linux-amd64"
SHIPGO_SIGNING_SEED="$(tr -d '\n' < "$SHIPGO_MANUAL_SEED")" \
  "$SHIPGO_MANUAL_BIN" sign example/demo-api "$tag" "$dir/demo-api-linux-amd64"
printf '%s\n' "$tag" > "$SHIPGO_MANUAL_TAGFILE"
EOF
chmod 0755 "$SANDBOX/bin/release"

cat > "$SANDBOX/bin/webhook" <<'EOF'
#!/bin/sh
set -eu
tag=${1:?usage: webhook vX.Y.Z}
: "${SHIPGO_WEBHOOK_SECRET:?}" "${SHIPGO_SERVE_PORT:?}"
body=$(printf '{"repository":{"id":123456789,"full_name":"example/demo-api"},"action":"published","release":{"tag_name":"%s"}}' "$tag")
sig=$(python3 -c 'import hashlib,hmac,sys; print(hmac.new(sys.argv[1].encode(),sys.argv[2].encode(),hashlib.sha256).hexdigest())' "$SHIPGO_WEBHOOK_SECRET" "$body")
curl -sS -o /dev/null -w '%{http_code}\n' -X POST \
  -H "X-GitHub-Event: release" \
  -H "X-Hub-Signature-256: sha256=$sig" \
  -H "Content-Type: application/json" \
  --data-binary "$body" \
  "http://127.0.0.1:$SHIPGO_SERVE_PORT/webhooks/github/demo-api"
EOF
chmod 0755 "$SANDBOX/bin/webhook"

cat > "$CONFIG" <<EOF
{
  "Repository": "example/demo-api",
  "RepositoryID": 123456789,
  "Artifact": "demo-api-linux-amd64",
  "Root": "$ROOT",
  "Unit": "demo-api.service",
  "Health": "http://127.0.0.1:$HEALTH_PORT/health",
  "PublicKey": "$PUB",
  "Listen": "127.0.0.1:$SERVE_PORT"
}
EOF

cat > "$FAKE_SYSTEMCTL" <<EOF
#!/bin/sh
set -eu
action=\$1
unit=\$2
[ "\$unit" = "demo-api.service" ] || { echo "unexpected unit: \$unit" >&2; exit 2; }
printf '%s %s %s\n' "\$(date -u +%FT%TZ)" "\$action" "\$unit" >> "$SANDBOX/systemctl.log"
case "\$action" in
  restart)
    tag=""
    if [ -L "$ROOT/current" ]; then
      tag=\$(basename "\$(readlink "$ROOT/current")")
    fi
    if [ -f "$SANDBOX/fail-restart" ] && [ "\$(cat "$SANDBOX/fail-restart")" = "\$tag" ]; then
      echo "fake systemctl: restart refused for \$tag" >&2
      exit 1
    fi
    ;;
  stop) ;;
  *) echo "unexpected action: \$action" >&2; exit 2 ;;
esac
EOF
chmod 0755 "$FAKE_SYSTEMCTL"

export SHIPGO_API="http://127.0.0.1:$API_PORT"
export SHIPGO_SYSTEMCTL="$FAKE_SYSTEMCTL"
export SHIPGO_TOKEN=test
export SHIPGO_WEBHOOK_SECRET="0123456789abcdef0123456789abcdef"
export SHIPGO_SERVE_PORT="$SERVE_PORT"
export SHIPGO_MANUAL_ASSETS="$ASSETS"
export SHIPGO_MANUAL_SEED="$SEED"
export SHIPGO_MANUAL_TAGFILE="$TAGFILE"
export SHIPGO_MANUAL_BIN="$BIN"

make_release() { "$SANDBOX/bin/release" "$1"; }
run() {
  echo
  echo "==> shipgo $*"
  "$BIN" "$@"
}
run_fail() {
  echo
  echo "==> shipgo $* (expected failure)"
  if "$BIN" "$@" >"$SANDBOX/expected-failure.out" 2>&1; then
    echo "ERROR: command succeeded unexpectedly" >&2
    cat "$SANDBOX/expected-failure.out" >&2
    exit 1
  fi
  cat "$SANDBOX/expected-failure.out"
  echo "OK: failed as expected"
}
current() { readlink "$ROOT/current" 2>/dev/null || true; }
expect_current() {
  local want=$1 got
  got=$(current)
  if [ "$got" != "releases/$want" ]; then
    echo "ERROR: current is '$got', want 'releases/$want'" >&2
    exit 1
  fi
  echo "OK: current -> $got"
}
expect_state() {
  local field=$1 want=$2
  "$BIN" status "$CONFIG" > "$SANDBOX/status.json"
  python3 - "$SANDBOX/status.json" "$field" "$want" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as f:
    state = json.load(f)
field, want = sys.argv[2], sys.argv[3]
if state.get(field) != want:
    raise SystemExit(f"state {field}={state.get(field)!r}, want {want!r}: {state}")
PY
  echo "OK: state $field=$want"
}
wait_state() {
  local field=$1 want=$2
  for _ in {1..200}; do
    if "$BIN" status "$CONFIG" > "$SANDBOX/status.json" 2>/dev/null; then
      if python3 - "$SANDBOX/status.json" "$field" "$want" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as f:
    state = json.load(f)
raise SystemExit(0 if state.get(sys.argv[2]) == sys.argv[3] else 1)
PY
      then
        return 0
      fi
    fi
    sleep 0.1
  done
  echo "ERROR: timed out waiting for state $field=$want" >&2
  cat "$SANDBOX/status.json" >&2 2>/dev/null || true
  exit 1
}

make_release v1.0.0

echo "==> starting fake GitHub and health server"
python3 "$REPO_ROOT/scripts/manual/fake_github.py" \
  --assets "$ASSETS" \
  --tag-file "$TAGFILE" \
  --api-port "$API_PORT" \
  --health-port "$HEALTH_PORT" \
  --current-link "$ROOT/current" \
  --fail-tag-file "$SANDBOX/fail-health" \
  --token test >"$SANDBOX/server.log" 2>&1 &
SERVER_PID=$!

ready=0
for _ in {1..100}; do
  if curl -fsS -H "Authorization: Bearer test" \
    "http://127.0.0.1:$API_PORT/repos/example/demo-api/releases/latest" >/dev/null 2>&1; then
    ready=1
    break
  fi
  if ! kill -0 "$SERVER_PID" 2>/dev/null; then
    echo "fake server exited" >&2
    cat "$SANDBOX/server.log" >&2
    exit 1
  fi
  sleep 0.05
done
if [ "$ready" -ne 1 ]; then
  echo "fake server did not become ready" >&2
  cat "$SANDBOX/server.log" >&2
  exit 1
fi

if [ "$MODE" = shell ]; then
  KEEP=1
  cat <<EOF

Sandbox: $SANDBOX
The manual CLI, release helper and webhook helper are on PATH.
Environment is ready: SHIPGO_API, SHIPGO_SYSTEMCTL, SHIPGO_TOKEN, CFG.

Try:
  shipgo check "\$CFG"
  shipgo deploy "\$CFG"
  shipgo status "\$CFG" | python3 -m json.tool
  shipgo history "\$CFG"
  shipgo rollback "\$CFG"

  release v6.0.0                 # publish a new signed fake release
  shipgo deploy "\$CFG"          # activate it
  echo v6.0.0 > "\$SANDBOX/fail-health"   # make v6 unhealthy
  shipgo deploy "\$CFG"          # fails and restores the previous release

  shipgo serve "\$CFG" &         # start the webhook receiver
  webhook v7.0.0                 # publish v7 first with: release v7.0.0

Exit the shell to stop the fake services.
EOF
  (
    export PATH="$SANDBOX/bin:$PATH"
    export CFG="$CONFIG"
    export SANDBOX
    export PS1='shipgo-manual$ '
    cd "$SANDBOX"
    bash --noprofile --norc -i
  )
  exit 0
fi

echo "==> scenario 1: first deploy"
run check "$CONFIG"
run deploy "$CONFIG"
expect_current v1.0.0
expect_state Current v1.0.0
expect_state Highest v1.0.0
run status "$CONFIG"
run history "$CONFIG"

echo "==> scenario 2: upgrade and one-level rollback"
make_release v2.0.0
run deploy "$CONFIG"
expect_current v2.0.0
expect_state Current v2.0.0
expect_state Previous v1.0.0
run rollback "$CONFIG"
expect_current v1.0.0
expect_state Current v1.0.0
expect_state Previous ""
run deploy "$CONFIG"
expect_current v1.0.0

echo "==> scenario 3: unhealthy release restores the previous one"
make_release v3.0.0
echo v3.0.0 > "$SANDBOX/fail-health"
run_fail deploy "$CONFIG"
expect_current v1.0.0
expect_state Pending ""
rm -f "$SANDBOX/fail-health"

echo "==> scenario 4: failed restart restores the previous one"
make_release v4.0.0
echo v4.0.0 > "$SANDBOX/fail-restart"
run_fail deploy "$CONFIG"
expect_current v1.0.0
expect_state Pending ""
rm -f "$SANDBOX/fail-restart"

echo "==> scenario 5: recover from a simulated interrupted deployment"
python3 - "$ROOT/state.json" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as f:
    state = json.load(f)
state["Pending"] = "v4.0.0"
with open(sys.argv[1], "w", encoding="utf-8") as f:
    json.dump(state, f)
PY
run recover "$CONFIG"
expect_current v1.0.0
expect_state Pending ""

echo "==> scenario 6: signed webhook through shipgo serve"
make_release v5.0.0
"$BIN" serve "$CONFIG" >"$SANDBOX/serve.log" 2>&1 &
SERVE_PID=$!
ready=0
for _ in {1..100}; do
  if curl -sS -o /dev/null --max-time 1 "http://127.0.0.1:$SERVE_PORT/" 2>/dev/null; then
    ready=1
    break
  fi
  if ! kill -0 "$SERVE_PID" 2>/dev/null; then
    echo "serve exited" >&2
    cat "$SANDBOX/serve.log" >&2
    exit 1
  fi
  sleep 0.1
done
if [ "$ready" -ne 1 ]; then
  echo "serve did not become ready" >&2
  cat "$SANDBOX/serve.log" >&2
  exit 1
fi
body='{"repository":{"id":123456789,"full_name":"example/demo-api"},"action":"published","release":{"tag_name":"v5.0.0"}}'
sig=$(python3 -c 'import hashlib,hmac,sys; print(hmac.new(sys.argv[1].encode(),sys.argv[2].encode(),hashlib.sha256).hexdigest())' "$SHIPGO_WEBHOOK_SECRET" "$body")
code=$(curl -sS -o "$SANDBOX/webhook.out" -w '%{http_code}' -X POST \
  -H "X-GitHub-Event: release" \
  -H "X-Hub-Signature-256: sha256=$sig" \
  -H "Content-Type: application/json" \
  --data-binary "$body" \
  "http://127.0.0.1:$SERVE_PORT/webhooks/github/demo-api")
if [ "$code" != "202" ]; then
  echo "ERROR: webhook returned $code, want 202" >&2
  cat "$SANDBOX/webhook.out" >&2
  exit 1
fi
for _ in {1..200}; do
  [ "$(current)" = "releases/v5.0.0" ] && break
  sleep 0.1
done
expect_current v5.0.0
wait_state Current v5.0.0
expect_state Current v5.0.0
expect_state Highest v5.0.0
kill "$SERVE_PID" 2>/dev/null || true
wait "$SERVE_PID" 2>/dev/null || true
SERVE_PID=""

echo
echo "All manual checks passed."
echo "State:"
cat "$ROOT/state.json"
echo
echo "History:"
cat "$ROOT/history.log"
echo "systemctl calls:"
cat "$SANDBOX/systemctl.log"
if [ "$KEEP" -eq 0 ]; then
  echo
  echo "Run again with --keep to inspect the staged releases and logs."
fi
