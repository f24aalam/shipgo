package main

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLifecycle(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	a := &App{Config: Config{Repository: "team/api", Artifact: "api-linux", PublicKey: hex.EncodeToString(pub), Root: t.TempDir()}, token: "test"}
	var tag atomic.Value
	tag.Store("v1.0.0")
	var broken atomic.Bool
	var restarts int
	current := func() string { v, _ := os.Readlink(a.path("current")); return v }
	a.restart = func(start bool) error {
		restarts++
		if current() == "releases/v4.0.0" {
			return fmt.Errorf("restart failed")
		}
		return nil
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			if current() == "releases/v3.0.0" {
				w.WriteHeader(503)
			}
			return
		}
		if r.Header.Get("Authorization") != "Bearer test" {
			w.WriteHeader(401)
			return
		}
		v := tag.Load().(string)
		data := []byte("binary " + v)
		switch r.URL.Path {
		case "/repos/team/api/releases/latest":
			fmt.Fprintf(w, `{"tag_name":%q,"assets":[{"id":1,"name":"api-linux"},{"id":2,"name":"api-linux.sig"}]}`, v)
		case "/repos/team/api/releases/assets/1":
			w.Write(data)
			if broken.Load() {
				w.Write([]byte("bad"))
			}
		case "/repos/team/api/releases/assets/2":
			h := sha256.Sum256(data)
			w.Write(ed25519.Sign(key, message(a.Repository, v, a.Artifact, h[:])))
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	a.api = server.URL
	a.Health = server.URL + "/health"
	step := func(action, want string, fail bool) {
		t.Helper()
		e := a.execute(action)
		if (e != nil) != fail || current() != want {
			t.Fatalf("%s: %v, active %q expected %q", action, e, current(), want)
		}
	}
	const first = "releases/v1.0.0"
	step("check", "", false)
	step("deploy", first, false)
	step("deploy", first, false)
	tag.Store("v2.0.0")
	broken.Store(true)
	step("deploy", first, true)
	if restarts != 1 {
		t.Fatal("unexpected restart")
	}
	broken.Store(false)
	step("deploy", "releases/v2.0.0", false)
	step("rollback", first, false)
	step("deploy", first, false)
	tag.Store("v3.0.0")
	step("deploy", first, true)
	tag.Store("v4.0.0")
	step("deploy", first, true)
	if e := a.save(state{Current: "v1.0.0", Highest: "v2.0.0", Pending: "v4.0.0"}); e != nil {
		t.Fatal(e)
	}
	step("deploy", first, true)
	step("recover", first, false)
	tag.Store("v10.0.0")
	step("deploy", "releases/v10.0.0", false)
}
func TestWebhook(t *testing.T) {
	a := App{Config: Config{Repository: "team/api", RepositoryID: 42}, secret: strings.Repeat("a", 32)}
	q := make(chan struct{}, 1)
	h := a.handler(q)
	body := `{"repository":{"id":42,"full_name":"team/api"},"action":"published","release":{"tag_name":"v1.0.0"}}`
	for _, tc := range []struct {
		body, key string
		code      int
	}{{body, "BAD", 403}, {strings.Replace(body, "42", "44", 1), a.secret, 403}, {strings.Replace(body, "published", "edited", 1), a.secret, 204}, {body, a.secret, 202}, {body, a.secret, 202}} {
		r := httptest.NewRequest("POST", "/webhooks/github/api", strings.NewReader(tc.body))
		m := hmac.New(sha256.New, []byte(tc.key))
		m.Write([]byte(tc.body))
		r.Header.Set("X-Hub-Signature-256", fmt.Sprintf("sha256=%x", m.Sum(nil)))
		r.Header.Set("X-GitHub-Event", "release")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatalf("got %d want %d", w.Code, tc.code)
		}
	}
	if len(q) != 1 {
		t.Fatal("expected one wakeup")
	}
}

func TestSignerAndConfig(t *testing.T) {
	dir := t.TempDir()
	seed := dir + "/test.seed"
	if err := run([]string{"keygen", seed}); err != nil {
		t.Fatal(err)
	}
	if run([]string{"keygen", seed}) == nil {
		t.Fatal("overwrote seed")
	}
	raw, _ := os.ReadFile(seed)
	t.Setenv("SHIPGO_SIGNING_SEED", strings.TrimSpace(string(raw)))
	b, _ := hex.DecodeString(os.Getenv("SHIPGO_SIGNING_SEED"))
	pub := ed25519.NewKeyFromSeed(b).Public().(ed25519.PublicKey)
	config, e := os.ReadFile("examples/demo.json")
	if e != nil {
		t.Fatal(e)
	}
	path := dir + "/config.json"
	if e = os.WriteFile(path, []byte(strings.Replace(string(config), "REPLACE_WITH_64_HEX_CHARACTERS", hex.EncodeToString(pub), 1)), 0600); e != nil {
		t.Fatal(e)
	}
	a, e := load(path)
	if e != nil {
		t.Fatal(e)
	}
	asset := dir + "/" + a.Artifact
	if e = os.WriteFile(asset, []byte("a"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = run([]string{"sign", a.Repository, "v1.0.0", asset}); e != nil {
		t.Fatal(e)
	}
	for _, suffix := range []string{"", ".sig"} {
		if e = os.Rename(asset+suffix, dir+"/app"+suffix); e != nil {
			t.Fatal(e)
		}
	}
	if e = a.verify(dir, "v1.0.0"); e != nil {
		t.Fatal(e)
	}
	if a.verify(dir, "v1.0.1") == nil {
		t.Fatal("accepted retagged asset")
	}
	a.Repository = "other/api"
	if a.verify(dir, "v1.0.0") == nil {
		t.Fatal("accepted cross-repository asset")
	}
}
