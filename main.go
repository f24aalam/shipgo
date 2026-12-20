// ShipGo deploys signed GitHub release binaries and static websites on Linux.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type Config struct {
	Hooks                                                             Hooks `json:"hooks"`
	Repository, Artifact, Root, Unit, Health, PublicKey, Listen, Mode string
	RepositoryID                                                      int64
}
type App struct {
	Config
	api, token, secret string
	restart            func(bool) error
}

var apiBase = "https://api.github.com"

var repoRE = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*/[A-Za-z0-9_-][A-Za-z0-9_.-]*$`)
var nameRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@-]*$`)
var version = regexp.MustCompile(`^v(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

func load(path string) (*App, error) {
	data, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	a := &App{api: apiBase, token: os.Getenv("SHIPGO_TOKEN"), secret: os.Getenv("SHIPGO_WEBHOOK_SECRET")}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if e = d.Decode(&a.Config); e != nil {
		return nil, e
	}
	if d.Decode(new(any)) != io.EOF {
		return nil, errors.New("extra config data")
	}
	u, e := url.Parse(a.Health)
	key, ke := hex.DecodeString(a.PublicKey)
	if e != nil || u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback() || u.User != nil || ke != nil || len(key) != 32 ||
		!repoRE.MatchString(a.Repository) || a.RepositoryID <= 0 || !nameRE.MatchString(a.Artifact) || !filepath.IsAbs(a.Root) || filepath.Clean(a.Root) != a.Root || a.Root == "/" {
		return nil, errors.New("invalid config: check repository, ID, asset, absolute root, loopback health URL and Ed25519 public key")
	}
	switch a.Mode {
	case "", "binary":
		if !nameRE.MatchString(a.Unit) || !strings.HasSuffix(a.Unit, ".service") {
			return nil, errors.New("binary mode requires a systemd service Unit")
		}
	case "static":
		if a.Unit != "" || !strings.HasSuffix(a.Artifact, ".tar.gz") {
			return nil, errors.New("static mode requires a .tar.gz artifact and no Unit")
		}
		for _, h := range []*Hook{a.Hooks.Before, a.Hooks.After, a.Hooks.Failure} {
			if h != nil && len(h.Command) > 0 && h.Command[0] == "{release}/app" {
				return nil, errors.New("static mode requires absolute hook executables")
			}
		}
	default:
		return nil, errors.New("Mode must be binary or static")
	}
	if err := a.Hooks.validate(); err != nil {
		return nil, err
	}
	a.restart = a.systemd
	return a, nil
}
func message(repo, tag, asset string, digest []byte) []byte {
	return []byte(fmt.Sprintf("shipgo-v1\n%s\n%s\n%s\n%x\n", repo, tag, asset, digest))
}
func sign(args []string) error {
	seed, e := hex.DecodeString(os.Getenv("SHIPGO_SIGNING_SEED"))
	if e != nil || len(seed) != 32 || !repoRE.MatchString(args[0]) || !version.MatchString(args[1]) || !nameRE.MatchString(filepath.Base(args[2])) {
		return errors.New("invalid seed, repository, tag or file")
	}
	f, e := os.Open(args[2])
	if e != nil {
		return e
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return e
	}
	sig := ed25519.Sign(ed25519.NewKeyFromSeed(seed), message(args[0], args[1], filepath.Base(args[2]), h.Sum(nil)))
	return os.WriteFile(args[2]+".sig", sig, 0644)
}
func run(args []string) error {
	if len(args) == 2 && args[0] == "keygen" {
		pub, priv, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return e
		}
		f, e := os.OpenFile(args[1], os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		_, e = fmt.Fprintf(f, "%x\n", priv.Seed())
		ce := f.Close()
		if e != nil {
			return e
		}
		if ce != nil {
			return ce
		}
		fmt.Printf("%x\n", []byte(pub))
		return nil
	}
	if len(args) == 4 && args[0] == "sign" {
		return sign(args[1:])
	}
	const usage = "shipgo keygen SEED_FILE | sign OWNER/REPO vX.Y.Z FILE | {check|deploy|serve|status|rollback|recover|history} CONFIG.json"
	if len(args) != 2 || !strings.Contains(" check deploy serve status rollback recover history ", " "+args[0]+" ") {
		return errors.New(usage)
	}
	a, e := load(args[1])
	if e != nil {
		return e
	}
	if args[0] == "serve" {
		return a.serve()
	}
	return a.execute(args[0])
}
func main() {
	if e := run(os.Args[1:]); e != nil {
		log.Fatal(e)
	}
}
