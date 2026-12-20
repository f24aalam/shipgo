package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

type release struct {
	Tag               string `json:"tag_name"`
	Draft, Prerelease bool
	Assets            []struct {
		ID   int64
		Name string
	}
}

func (r release) asset(name string) (string, error) {
	for _, v := range r.Assets {
		if v.Name == name && v.ID > 0 {
			return fmt.Sprintf("assets/%d", v.ID), nil
		}
	}
	return "", fmt.Errorf("release missing %s", name)
}
func (a *App) get(path string, out io.Writer, limit int64) error {
	req, e := http.NewRequest("GET", a.api+"/repos/"+a.Repository+"/releases/"+path, nil)
	if e != nil {
		return e
	}
	if a.token != "" {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}
	if path != "latest" {
		req.Header.Set("Accept", "application/octet-stream")
	}
	client := http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 5 || r.URL.Scheme != "https" {
			return errors.New("invalid redirect")
		}
		r.Header.Del("Authorization")
		return nil
	}}
	resp, e := client.Do(req)
	if e != nil {
		return errors.New("release request failed; check network and redirects")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("GitHub %s: HTTP %d", path, resp.StatusCode)
	}
	n, e := io.Copy(out, io.LimitReader(resp.Body, limit+1))
	if e != nil {
		return e
	}
	if n == 0 || n > limit {
		return errors.New("invalid download size")
	}
	return nil
}
func (a *App) latest() (release, error) {
	var r release
	var b bytes.Buffer
	if e := a.get("latest", &b, 4<<20); e != nil {
		return r, e
	}
	if e := json.Unmarshal(b.Bytes(), &r); e != nil {
		return r, e
	}
	if r.Draft || r.Prerelease || !version.MatchString(r.Tag) {
		return r, errors.New("expected stable vX.Y.Z")
	}
	return r, nil
}
func (a *App) assetFile() string {
	if a.Mode == "static" {
		return "site.tar.gz"
	}
	return "app"
}

func (a *App) verifyRelease(dir, tag string) error {
	if err := a.verify(dir, tag); err != nil {
		return err
	}
	if a.Mode == "static" {
		return staticSite(dir, false)
	}
	return nil
}

func (a *App) verify(dir, tag string) error {
	f, e := os.Open(filepath.Join(dir, a.assetFile()))
	if e != nil {
		return e
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return e
	}
	sig, e := os.ReadFile(filepath.Join(dir, a.assetFile()+".sig"))
	if e != nil {
		return e
	}
	key, _ := hex.DecodeString(a.PublicKey)
	if !ed25519.Verify(key, message(a.Repository, tag, a.Artifact, h.Sum(nil)), sig) {
		return errors.New("bad release signature")
	}
	return nil
}
func (a *App) stage(r release) error {
	dest := a.path("releases", r.Tag)
	if _, e := os.Stat(dest); e == nil {
		return a.verifyRelease(dest, r.Tag)
	}
	tmp, e := os.MkdirTemp(a.path("releases"), ".stage-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmp)
	for _, suffix := range []string{".sig", ""} {
		path, e := r.asset(a.Artifact + suffix)
		if e != nil {
			return e
		}
		f, e := os.Create(filepath.Join(tmp, a.assetFile()+suffix))
		if e != nil {
			return e
		}
		limit := int64(256 << 20)
		if suffix != "" {
			limit = 64
		}
		e = a.get(path, f, limit)
		ce := f.Close()
		if e != nil {
			return e
		}
		if ce != nil {
			return ce
		}
	}
	if e = a.verify(tmp, r.Tag); e != nil {
		return e
	}
	if a.Mode == "static" {
		if e = staticSite(tmp, true); e != nil {
			return e
		}
	} else if e = os.Chmod(filepath.Join(tmp, "app"), 0755); e != nil {
		return e
	}
	if e = os.Chmod(tmp, 0755); e != nil {
		return e
	}
	return os.Rename(tmp, dest)
}
