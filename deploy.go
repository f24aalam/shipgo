package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

type state struct{ Current, Previous, Highest, Pending string }

var systemctlPath = "/usr/bin/systemctl"

func (a *App) path(parts ...string) string { return filepath.Join(a.Root, filepath.Join(parts...)) }
func newer(v, old string) bool {
	if old == "" {
		return true
	}
	x, y := version.FindStringSubmatch(v), version.FindStringSubmatch(old)
	for i := 1; i <= 3; i++ {
		n, _ := strconv.Atoi(x[i])
		m, _ := strconv.Atoi(y[i])
		if n != m {
			return n > m
		}
	}
	return false
}
func (a *App) save(s state) error {
	data, _ := json.Marshal(s)
	tmp := a.path(".state.tmp")
	if e := os.WriteFile(tmp, data, 0600); e != nil {
		return e
	}
	return os.Rename(tmp, a.path("state.json"))
}
func (a *App) systemd(start bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	action := "restart"
	if !start {
		action = "stop"
	}
	cmd := exec.CommandContext(ctx, systemctlPath, action, a.Unit)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
func (a *App) healthy() error {
	c := http.Client{Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for i := 0; i < 5; i++ {
		if i > 0 {
			time.Sleep(time.Second)
		}
		resp, e := c.Get(a.Health)
		if e == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return nil
			}
		}
	}
	return errors.New("health check failed")
}
func (a *App) activate(tag string) error {
	if tag == "" {
		if a.Mode != "static" {
			if e := a.restart(false); e != nil {
				return e
			}
		}
		e := os.Remove(a.path("current"))
		if os.IsNotExist(e) {
			return nil
		}
		return e
	}
	if e := a.verifyRelease(a.path("releases", tag), tag); e != nil {
		return e
	}
	tmp := a.path(".next")
	os.Remove(tmp)
	if e := os.Symlink(filepath.Join("releases", tag), tmp); e != nil {
		return e
	}
	if e := os.Rename(tmp, a.path("current")); e != nil {
		return e
	}
	if a.Mode != "static" {
		if e := a.restart(true); e != nil {
			return e
		}
	}
	return a.healthy()
}
func (a *App) restore(s state) error {
	if e := a.activate(s.Current); e != nil {
		return fmt.Errorf("restore failed, inspect service then run recover: %w", e)
	}
	s.Pending = ""
	return a.save(s)
}
func (a *App) execute(action string) (err error) {
	if e := os.MkdirAll(a.path("releases"), 0755); e != nil {
		return e
	}
	lock, e := os.OpenFile(a.path(".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return e
	}
	defer lock.Close()
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return fmt.Errorf("deployment lock: %w", e)
	}
	var s state
	data, e := os.ReadFile(a.path("state.json"))
	if e == nil {
		if e = json.Unmarshal(data, &s); e != nil {
			return e
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	for _, v := range []string{s.Current, s.Previous, s.Highest, s.Pending} {
		if v != "" && !version.MatchString(v) {
			return errors.New("invalid state")
		}
	}
	if action == "status" {
		return json.NewEncoder(os.Stdout).Encode(s)
	}
	if action == "history" {
		f, e := os.Open(a.path("history.log"))
		if e != nil {
			return e
		}
		defer f.Close()
		_, e = io.Copy(os.Stdout, f)
		return e
	}
	if action == "recover" && s.Pending == "" {
		return errors.New("nothing pending")
	}
	if action != "recover" {
		if s.Pending != "" {
			return errors.New("interrupted deployment: run recover")
		}
		target, e := os.Readlink(a.path("current"))
		if (s.Current == "" && !os.IsNotExist(e)) || (s.Current != "" && (e != nil || target != "releases/"+s.Current)) {
			return errors.New("current symlink disagrees with state")
		}
	}
	tag := s.Previous
	switch action {
	case "deploy", "check":
		r, e := a.latest()
		if e != nil {
			return e
		}
		tag = r.Tag
		if !newer(tag, s.Highest) {
			log.Printf("no newer release (latest %s, highest %s)", tag, s.Highest)
			return nil
		}
		if action == "check" {
			fmt.Println(tag)
			return nil
		}
		if e = a.stage(r); e != nil {
			return e
		}
	case "rollback":
		if tag == "" {
			return errors.New("no previous release")
		}
	case "recover":
		tag = s.Current
	default:
		return errors.New("unknown command")
	}
	history, e := os.OpenFile(a.path("history.log"), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0600)
	if e != nil {
		return e
	}
	defer history.Close()
	defer func() {
		fmt.Fprintf(history, "%s %s %s error=%v\n", time.Now().UTC().Format(time.RFC3339), action, tag, err)
	}()
	if action == "recover" {
		return a.restore(s)
	}
	// Hooks run only for new verified releases. Rollback and recovery never
	// replay migrations or application side effects.
	if action == "deploy" {
		defer func() {
			if err != nil {
				if cause := a.runHook("on_failure", a.Hooks.Failure, tag); cause != nil {
					err = errors.Join(err, fmt.Errorf("on_failure: %w", cause))
				}
			}
		}()
		if cause := a.runHook("before_deploy", a.Hooks.Before, tag); cause != nil {
			return fmt.Errorf("before_deploy: %w", cause)
		}
	}
	s.Pending = tag
	if e = a.save(s); e != nil {
		return e
	}
	e = a.activate(tag)
	if e == nil && action == "deploy" {
		if cause := a.runHook("after_deploy", a.Hooks.After, tag); cause != nil {
			e = fmt.Errorf("after_deploy: %w", cause)
		}
	}
	if e != nil {
		if re := a.restore(s); re != nil {
			return errors.Join(e, re)
		}
		return fmt.Errorf("activation failed, previous state restored: %w", e)
	}
	s.Previous, s.Current, s.Pending = s.Current, tag, ""
	if action == "deploy" {
		s.Highest = tag
	} else {
		s.Previous = ""
	}
	if e = a.save(s); e != nil {
		return errors.Join(e, errors.New("run recover before next deployment"))
	}
	log.Printf("%s active", tag)
	return nil
}
