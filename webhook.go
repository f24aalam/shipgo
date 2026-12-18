package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"time"
)

// Treat deliveries only as wakeups. Never trust a payload URL or execute its contents.
func (a *App) handler(queue chan<- struct{}) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /webhooks/github/"+strings.Split(a.Repository, "/")[1], func(w http.ResponseWriter, r *http.Request) {
		body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
		if e != nil {
			w.WriteHeader(413)
			return
		}
		raw, ok := strings.CutPrefix(r.Header.Get("X-Hub-Signature-256"), "sha256=")
		sig, e := hex.DecodeString(raw)
		mac := hmac.New(sha256.New, []byte(a.secret))
		mac.Write(body)
		if len(a.secret) < 32 || !ok || e != nil || !hmac.Equal(sig, mac.Sum(nil)) {
			w.WriteHeader(403)
			return
		}
		event := r.Header.Get("X-GitHub-Event")
		if event == "ping" {
			w.WriteHeader(200)
			return
		}
		var p struct {
			Action     string
			Repository struct {
				ID   int64
				Name string `json:"full_name"`
			}
			Release release
		}
		if json.Unmarshal(body, &p) != nil {
			w.WriteHeader(400)
			return
		}
		if p.Repository.ID != a.RepositoryID || p.Repository.Name != a.Repository {
			w.WriteHeader(403)
			return
		}
		if event != "release" || p.Action != "published" || p.Release.Draft || p.Release.Prerelease || !version.MatchString(p.Release.Tag) {
			w.WriteHeader(204)
			return
		}
		select {
		case queue <- struct{}{}:
		default:
		}
		w.WriteHeader(202)
	})
	return mux
}
func (a *App) serve() error {
	host, _, e := net.SplitHostPort(a.Listen)
	if e != nil || !net.ParseIP(host).IsLoopback() || len(a.secret) < 32 {
		return errors.New("need loopback Listen and SHIPGO_WEBHOOK_SECRET of at least 32 bytes")
	}
	q := make(chan struct{}, 1)
	go func() {
		for range q {
			if e := a.execute("deploy"); e != nil {
				log.Print(e)
			}
		}
	}()
	srv := http.Server{Addr: a.Listen, Handler: a.handler(q), ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second}
	return srv.ListenAndServe()
}
