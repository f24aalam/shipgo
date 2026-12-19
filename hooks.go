package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type Hooks struct {
	Before  *Hook `json:"before_deploy"`
	After   *Hook `json:"after_deploy"`
	Failure *Hook `json:"on_failure"`
}

type Hook struct {
	Command         []string `json:"command"`
	User            string   `json:"user"`
	EnvironmentFile string   `json:"environment_file"`
	Timeout         string   `json:"timeout"`
}

func (h Hook) deadline() (time.Duration, error) {
	if h.Timeout == "" {
		return 5 * time.Minute, nil
	}
	d, err := time.ParseDuration(h.Timeout)
	if err != nil || d <= 0 {
		return 0, errors.New("timeout must be a positive duration")
	}
	return d, nil
}

func (h Hook) credential() (*syscall.Credential, error) {
	if h.User == "" {
		if os.Geteuid() == 0 {
			return nil, errors.New("set a non-root hook user")
		}
		return nil, nil
	}
	u, err := user.Lookup(h.User)
	if err != nil {
		return nil, err
	}
	uid, err := strconv.ParseUint(u.Uid, 10, 32)
	if err != nil || uid == 0 {
		return nil, errors.New("invalid or root hook user")
	}
	gid, err := strconv.ParseUint(u.Gid, 10, 32)
	if err != nil || gid == 0 {
		return nil, errors.New("invalid or root hook group")
	}
	if os.Geteuid() != 0 {
		if int(uid) != os.Geteuid() {
			return nil, errors.New("cannot change hook user without root")
		}
		return nil, nil
	}
	// Drop supplementary groups as well as the privileged uid and gid.
	return &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}, nil
}

func (hooks Hooks) validate() error {
	for name, h := range map[string]*Hook{"before_deploy": hooks.Before, "after_deploy": hooks.After, "on_failure": hooks.Failure} {
		if h == nil {
			continue
		}
		if len(h.Command) == 0 || (h.Command[0] != "{release}/app" && !filepath.IsAbs(h.Command[0])) {
			return fmt.Errorf("%s requires an absolute executable or {release}/app", name)
		}
		if h.EnvironmentFile != "" && !filepath.IsAbs(h.EnvironmentFile) {
			return fmt.Errorf("%s requires an absolute environment_file", name)
		}
		if _, err := h.deadline(); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if _, err := h.credential(); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

var variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Only explicit app settings are passed to hooks. Never inherit the deployer's env.
func hookEnv(path string) ([]string, error) {
	env := []string{"PATH=/usr/bin:/bin"}
	if path == "" {
		return env, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	sc := bufio.NewScanner(file)
	for line := 1; sc.Scan(); line++ {
		s := strings.TrimSpace(sc.Text())
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		key, value, ok := strings.Cut(s, "=")
		if !ok || !variableName.MatchString(key) || strings.HasPrefix(key, "SHIPGO_") || key == "PATH" {
			return nil, fmt.Errorf("invalid or reserved environment key at line %d", line)
		}
		if len(value) >= 2 && (value[0] == '"' || value[0] == 39) && value[0] == value[len(value)-1] {
			value = value[1 : len(value)-1]
		}
		env = append(env, key+"="+value)
	}
	return env, sc.Err()
}

func (a *App) runHook(name string, h *Hook, tag string) error {
	if h == nil {
		return nil
	}
	log.Printf("%s %s", name, tag)
	if len(h.Command) == 0 {
		return errors.New("empty hook command")
	}
	dir := a.path("releases", tag)
	args := make([]string, len(h.Command))
	for i, arg := range h.Command {
		args[i] = strings.ReplaceAll(arg, "{release}", dir)
	}
	cred, err := h.credential()
	if err != nil {
		return err
	}
	env, err := hookEnv(h.EnvironmentFile)
	if err != nil {
		return err
	}
	timeout, err := h.deadline()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(env, "SHIPGO_VERSION="+tag, "SHIPGO_RELEASE="+dir, "SHIPGO_HOOK="+name)
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: cred, Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	// Keep arbitrary application output (which may include credentials) out of logs.
	err = cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
