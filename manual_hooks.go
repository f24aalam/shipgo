//go:build manual

package main

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// The manual build tag is for local rehearsals only. It lets the CLI talk to a
// loopback HTTP release server and a stand-in systemctl, so deploy, rollback and
// recovery can be exercised without GitHub credentials or root access.
func init() {
	if v := os.Getenv("SHIPGO_API"); v != "" {
		v = strings.TrimRight(v, "/")
		u, err := url.Parse(v)
		ok := err == nil && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" &&
			(u.Scheme == "https" || (u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback()))
		if !ok {
			fmt.Fprintln(os.Stderr, "manual build: ignoring SHIPGO_API; use https or loopback http")
		} else {
			apiBase = v
		}
	}
	if v := os.Getenv("SHIPGO_SYSTEMCTL"); v != "" {
		if !filepath.IsAbs(v) {
			fmt.Fprintln(os.Stderr, "manual build: ignoring SHIPGO_SYSTEMCTL; path must be absolute")
		} else {
			systemctlPath = v
		}
	}
}
