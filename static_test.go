package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

type archiveEntry struct {
	name string
	body string
	kind byte
}

func makeArchive(t *testing.T, entries ...archiveEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		h := &tar.Header{Name: entry.name, Typeflag: entry.kind, Mode: 0777, Size: int64(len(entry.body))}
		if entry.kind == tar.TypeSymlink || entry.kind == tar.TypeLink {
			h.Linkname = "../outside"
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(entry.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestStaticArchive(t *testing.T) {
	index := archiveEntry{"./index.html", "home", tar.TypeReg}
	valid := makeArchive(t, archiveEntry{"./", "", tar.TypeDir}, index, archiveEntry{"privacy/index.html", "privacy", tar.TypeReg})
	for _, tc := range []struct {
		name string
		data []byte
		ok   bool
	}{
		{"valid", valid, true},
		{"traversal", makeArchive(t, index, archiveEntry{"../outside", "bad", tar.TypeReg}), false},
		{"absolute", makeArchive(t, index, archiveEntry{"/outside", "bad", tar.TypeReg}), false},
		{"parent-component", makeArchive(t, index, archiveEntry{"nested/../other", "bad", tar.TypeReg}), false},
		{"file-directory-conflict", makeArchive(t, index, archiveEntry{"index.html/child", "bad", tar.TypeReg}), false},
		{"symlink", makeArchive(t, index, archiveEntry{"link", "", tar.TypeSymlink}), false},
		{"hardlink", makeArchive(t, index, archiveEntry{"link", "", tar.TypeLink}), false},
		{"fifo", makeArchive(t, index, archiveEntry{"pipe", "", tar.TypeFifo}), false},
		{"duplicate", makeArchive(t, index, archiveEntry{"index.html", "bad", tar.TypeReg}), false},
		{"missing-index", makeArchive(t, archiveEntry{"other.html", "bad", tar.TypeReg}), false},
		{"empty-index", makeArchive(t, archiveEntry{"index.html", "", tar.TypeReg}), false},
		{"truncated", valid[:len(valid)-5], false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "site.tar.gz"), tc.data, 0600); err != nil {
				t.Fatal(err)
			}
			err := staticSite(dir, true)
			if (err == nil) != tc.ok {
				t.Fatalf("extract: %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "outside")); !os.IsNotExist(err) {
				t.Fatal("archive escaped site root")
			}
			if !tc.ok {
				return
			}
			if err := staticSite(dir, false); err != nil {
				t.Fatal(err)
			}
			p := filepath.Join(dir, "site", "privacy", "index.html")
			info, err := os.Stat(p)
			if err != nil || info.Mode().Perm() != 0644 {
				t.Fatalf("unexpected file mode: %v %v", info, err)
			}
			extra := filepath.Join(dir, "site", "extra")
			if err := os.WriteFile(extra, []byte("extra"), 0644); err != nil {
				t.Fatal(err)
			}
			if staticSite(dir, false) == nil {
				t.Fatal("accepted extra public file")
			}
			if err := os.Remove(extra); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(p, extra); err != nil {
				t.Fatal(err)
			}
			if staticSite(dir, false) == nil {
				t.Fatal("accepted symlink in extracted site")
			}
			if err := os.Remove(extra); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("altered"), 0644); err != nil {
				t.Fatal(err)
			}
			if staticSite(dir, false) == nil {
				t.Fatal("accepted modified site")
			}
		})
	}
}

func TestStaticConfig(t *testing.T) {
	c := Config{Repository: "demo/site", RepositoryID: 42, Artifact: "site.tar.gz", Root: t.TempDir(), Health: "http://127.0.0.1:18090/", PublicKey: strings.Repeat("0", 64), Mode: "static"}
	for _, tc := range []struct {
		mode, asset, unit string
		ok                bool
	}{
		{"static", "site.tar.gz", "", true},
		{"static", "site.tar.gz", "demo.service", false},
		{"static", "site.zip", "", false},
		{"unknown", "site.tar.gz", "", false},
		{"", "binary", "demo.service", true},
		{"binary", "binary", "demo.service", true},
		{"binary", "binary", "", false},
	} {
		c.Mode, c.Artifact, c.Unit = tc.mode, tc.asset, tc.unit
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(c.Root, "config.json")
		if err := os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
		_, err = load(p)
		if (err == nil) != tc.ok {
			t.Fatalf("config %#v: %v", tc, err)
		}
	}
}

func TestStaticLifecycle(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	a := &App{Config: Config{Repository: "team/site", Artifact: "site.tar.gz", PublicKey: hex.EncodeToString(pub), Root: t.TempDir(), Mode: "static"}}
	a.restart = func(bool) error {
		t.Error("static deployment invoked systemd")
		return nil
	}
	var tag atomic.Value
	tag.Store("v1.0.0")
	var badSignature atomic.Bool
	data := make(map[string][]byte)
	for _, v := range []string{"v1.0.0", "v2.0.0", "v3.0.0", "v4.0.0", "v5.0.0"} {
		data[v] = makeArchive(t, archiveEntry{"index.html", v, tar.TypeReg}, archiveEntry{"privacy/index.html", "privacy", tar.TypeReg})
	}
	data["v5.0.0"] = makeArchive(t, archiveEntry{"../escape", "bad", tar.TypeReg})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := tag.Load().(string)
		switch r.URL.Path {
		case "/":
			body, err := os.ReadFile(a.path("current", "site", "index.html"))
			if err != nil || string(body) == "v3.0.0" {
				http.Error(w, "unhealthy", 503)
				return
			}
			w.Write(body)
		case "/repos/team/site/releases/latest":
			fmt.Fprintf(w, `{"tag_name":%q,"assets":[{"id":1,"name":"site.tar.gz"},{"id":2,"name":"site.tar.gz.sig"}]}`, v)
		case "/repos/team/site/releases/assets/1":
			w.Write(data[v])
		case "/repos/team/site/releases/assets/2":
			sum := sha256.Sum256(data[v])
			sig := ed25519.Sign(priv, message(a.Repository, v, a.Artifact, sum[:]))
			if badSignature.Load() {
				sig[0] ^= 1
			}
			w.Write(sig)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	a.api, a.Health = srv.URL, srv.URL+"/"
	step := func(action, want string, fail bool) {
		t.Helper()
		err := a.execute(action)
		got, _ := os.ReadFile(a.path("current", "site", "index.html"))
		if (err != nil) != fail || string(got) != want {
			t.Fatalf("%s: %v; got %q want %q", action, err, got, want)
		}
	}
	tag.Store("v3.0.0")
	step("deploy", "", true)
	if _, err := os.Lstat(a.path("current")); !os.IsNotExist(err) {
		t.Fatal("failed first deployment left an active symlink")
	}
	tag.Store("v1.0.0")
	step("deploy", "v1.0.0", false)
	tag.Store("v2.0.0")
	badSignature.Store(true)
	step("deploy", "v1.0.0", true)
	badSignature.Store(false)
	step("deploy", "v2.0.0", false)
	step("rollback", "v1.0.0", false)
	step("deploy", "v1.0.0", false)
	tag.Store("v3.0.0")
	step("deploy", "v1.0.0", true)
	tag.Store("v4.0.0")
	step("deploy", "v4.0.0", false)
	tag.Store("v5.0.0")
	step("deploy", "v4.0.0", true)
	if err := a.save(state{Current: "v1.0.0", Highest: "v4.0.0", Pending: "v4.0.0"}); err != nil {
		t.Fatal(err)
	}
	step("recover", "v1.0.0", false)
}
