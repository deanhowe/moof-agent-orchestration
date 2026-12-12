// Package engine connects job admission, local adapters, leases and Git checks.
package engine

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"moof-agent-orchestration/internal/admission"
)

type Config struct {
	Branch         string          `json:"branch"`
	Parallel       int             `json:"parallel"`
	TimeoutSeconds int             `json:"timeout_seconds"`
	MinFree        int             `json:"min_free_percent"`
	Lanes          map[string]Lane `json:"lanes"`
}

type Lane struct {
	Mode             string   `json:"mode"`
	Adapter          string   `json:"adapter"`
	Command          []string `json:"command"`
	Paths            []string `json:"paths,omitempty"`
	Check            []string `json:"check,omitempty"`
	Env              []string `json:"env,omitempty"`
	MinimumRemaining int      `json:"minimum_remaining_percent,omitempty"`
}

var laneName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,47}$`)
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func Decode(data []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("unexpected trailing data")
	}
	return nil
}

func (c Config) Validate() error {
	if c.Branch == "" || strings.HasPrefix(c.Branch, "-") || strings.HasPrefix(c.Branch, "agents/") {
		return errors.New("choose an integration branch outside agents/")
	}
	if c.Parallel < 1 || c.Parallel > 32 || c.TimeoutSeconds < 1 || c.TimeoutSeconds > 86400 || c.MinFree < 0 || c.MinFree > 100 {
		return errors.New("expected parallel 1..32, timeout_seconds 1..86400, min_free_percent 0..100")
	}
	if len(c.Lanes) == 0 {
		return errors.New("configure at least one lane")
	}
	for name, l := range c.Lanes {
		if !laneName.MatchString(name) {
			return fmt.Errorf("bad lane name %q", name)
		}
		if l.Mode != "read" && l.Mode != "write" {
			return fmt.Errorf("%s: mode must be read or write", name)
		}
		if l.Adapter != "stdio" && l.Adapter != "json" {
			return fmt.Errorf("%s: adapter must be stdio or json", name)
		}
		if len(l.Command) == 0 || l.Command[0] == "" || (len(l.Check) > 0 && l.Check[0] == "") {
			return fmt.Errorf("%s: expected an executable", name)
		}
		if l.Mode == "write" && (len(l.Paths) == 0 || len(l.Check) == 0) {
			return fmt.Errorf("%s: a writer requires paths and a check", name)
		}
		if l.MinimumRemaining < 0 || l.MinimumRemaining > 100 {
			return fmt.Errorf("%s: invalid allowance floor", name)
		}
		for _, p := range l.Paths {
			if !filepath.IsLocal(p) || filepath.Clean(p) != p || p == "." || strings.ContainsAny(p, "\x00\r\n") {
				return fmt.Errorf("%s: expected exact relative paths", name)
			}
			for _, part := range strings.Split(p, "/") {
				if strings.EqualFold(part, ".git") || strings.HasPrefix(strings.ToLower(part), ".env") {
					return fmt.Errorf("%s: reserved path component", name)
				}
			}
		}
		for _, v := range l.Env {
			if !envName.MatchString(v) || strings.HasPrefix(v, "GIT_") {
				return fmt.Errorf("%s: invalid environment name", name)
			}
		}
	}
	return nil
}

// An assignment cannot silently acquire new permissions while waiting.
func (c Config) contract(name string) string {
	data, _ := json.Marshal([]any{c.Branch, c.TimeoutSeconds, c.MinFree, name, c.Lanes[name]})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (e *Engine) admit(name string) error {
	l, ok := e.Config.Lanes[name]
	if !ok {
		return fmt.Errorf("lane %q is not configured", name)
	}
	for _, a := range [][]string{l.Command, l.Check} {
		if len(a) == 0 {
			continue
		}
		if strings.Contains(a[0], "/") && !filepath.IsAbs(a[0]) {
			return errors.New("use an absolute executable path or a name on PATH")
		}
		if _, err := exec.LookPath(a[0]); err != nil {
			return err
		}
	}
	for _, key := range l.Env {
		if os.Getenv(key) == "" {
			return fmt.Errorf("missing required variable %s", key)
		}
	}
	return admission.Check(e.Config.MinFree, filepath.Join(e.StateDir, name+".budget.json"), l.MinimumRemaining, time.Now())
}
