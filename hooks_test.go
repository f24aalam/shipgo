package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestDeploymentHooks(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("uses a non-root test account")
	}
	t.Setenv("SHIPGO_TOKEN", "private")
	t.Setenv("SHIPGO_WEBHOOK_SECRET", "another-private-value")
	pub, priv, _ := ed25519.GenerateKey(nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			w.Write([]byte(`{"tag_name":"v2.0.0"}`))
		}
	}))
	defer server.Close()
	a := App{Config: Config{Root: t.TempDir(), Repository: "demo/api", Artifact: "api", Health: server.URL + "/health", PublicKey: hex.EncodeToString(pub)}, api: server.URL}
	write := func(path, s string) {
		t.Helper()
		if e := os.WriteFile(path, []byte(s), 0700); e != nil {
			t.Fatal(e)
		}
	}
	app := `#!/bin/sh
set -eu
test -z "${SHIPGO_TOKEN-}${SHIPGO_WEBHOOK_SECRET-}"
test "$PWD" = "$SHIPGO_RELEASE"
test "$SHIPGO_VERSION" = v2.0.0
test "$SETTING" = 'a b=c'
test "$1" = 'literal $HOME'
echo "$SHIPGO_HOOK $(readlink ../../current)" >> ../../events
test "$SHIPGO_HOOK" != "$FAIL"
`
	const old = "v1.0.0"
	const next = "v2.0.0"
	for _, tag := range []string{old, next} {
		if err := os.MkdirAll(a.path("releases", tag), 0755); err != nil {
			t.Fatal(err)
		}
		write(a.path("releases", tag, "app"), app)
		sum := sha256.Sum256([]byte(app))
		write(a.path("releases", tag, "app.sig"), string(ed25519.Sign(priv, message(a.Repository, tag, a.Artifact, sum[:]))))
	}
	if e := a.save(state{Current: old, Highest: old}); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink("releases/"+old, a.path("current")); e != nil {
		t.Fatal(e)
	}
	restarts := 0
	a.restart = func(bool) error { restarts++; return nil }
	hook := &Hook{Command: []string{"{release}/app", "literal $HOME"}, EnvironmentFile: a.path("env")}
	a.Hooks = Hooks{Before: hook, After: hook, Failure: hook}
	if err := a.Hooks.validate(); err != nil {
		t.Fatal(err)
	}
	const before = "before_deploy releases/v1.0.0\n"
	const after = "after_deploy releases/v2.0.0\n"
	const failure = "on_failure releases/v1.0.0\n"
	for _, tc := range []struct {
		fail, events string
		count        int
	}{{"before_deploy", before + failure, 0}, {"after_deploy", before + after + failure, 2}, {"", before + after, 3}} {
		write(a.path("env"), "# app settings\nSETTING='a b=c'\nFAIL="+tc.fail)
		write(a.path("events"), "")
		err := a.execute("deploy")
		if tc.fail == "" && err != nil || tc.fail != "" && (err == nil || !strings.Contains(err.Error(), tc.fail)) {
			t.Fatalf("%s: %v", tc.fail, err)
		}
		events, _ := os.ReadFile(a.path("events"))
		if string(events) != tc.events || restarts != tc.count {
			t.Fatalf("%q restarts %d", events, restarts)
		}
	}
	for _, action := range []string{"deploy", "rollback"} {
		if err := a.execute(action); err != nil {
			t.Fatal(err)
		}
	}
	events, _ := os.ReadFile(a.path("events"))
	if string(events) != before+after {
		t.Fatal("hooks replayed")
	}
}

func TestHookValidation(t *testing.T) {
	for _, h := range []Hook{{}, {Command: []string{"relative"}}, {Command: []string{"/bin/true"}, Timeout: "-1s"}, {Command: []string{"/bin/true"}, EnvironmentFile: "relative"}, {Command: []string{"/bin/true"}, User: "root"}} {
		if (Hooks{Before: &h}).validate() == nil {
			t.Fatalf("accepted %#v", h)
		}
	}
	p := t.TempDir() + "/env"
	if err := os.WriteFile(p, []byte("SHIPGO_TOKEN=bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := hookEnv(p); err == nil {
		t.Fatal("reserved variable accepted")
	}
}
func TestHookTimeout(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("uses a non-root test account")
	}
	a := App{Config: Config{Root: t.TempDir()}}
	if err := os.MkdirAll(a.path("releases", "v1.0.0"), 0700); err != nil {
		t.Fatal(err)
	}
	err := a.runHook("before_deploy", &Hook{Command: []string{"/bin/sleep", "30"}, Timeout: "50ms"}, "v1.0.0")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
