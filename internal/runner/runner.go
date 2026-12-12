// Package runner executes one bounded local command without giving it a shell.
// It is deliberately provider-neutral. A caller supplies an argv vector and
// a small allowlist of environment variable names.
package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const maxOutput = 32 * 1024

const pipeWaitDelay = 500 * time.Millisecond

// Spec describes one local invocation. Command is argv, including argv[0].
// Env contains names to copy from the current process. Values are never
// accepted in this struct, which keeps credentials out of prompts and logs.
type Spec struct {
	Command []string
	Dir     string
	Input   string
	Env     []string
}

// Result is the bounded, combined output and cleanup evidence for a run.
type Result struct {
	Output    string
	Clean     bool
	Truncated bool
}

type boundedBuffer struct {
	b bytes.Buffer
	n int
}

func (w *boundedBuffer) Write(p []byte) (int, error) {
	w.n += len(p)
	left := maxOutput - w.b.Len()
	if left > 0 {
		if len(p) > left {
			_, _ = w.b.Write(p[:left])
		} else {
			_, _ = w.b.Write(p)
		}
	}
	return len(p), nil
}

// Run starts one process group, sends Input on stdin, and waits for its
// terminal state. Cancellation sends SIGTERM to the owned group, then SIGKILL
// after a short grace period. An unknown group state returns an error and
// Clean=false. No shell is involved and only this process group is signalled.
func Run(ctx context.Context, spec Spec) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if len(spec.Command) == 0 || strings.TrimSpace(spec.Command[0]) == "" {
		return Result{}, errors.New("runner: empty command")
	}
	if runtime.GOOS == "windows" {
		return Result{}, errors.New("runner: Windows process groups are unsupported")
	}
	cmd := exec.Command(spec.Command[0], spec.Command[1:]...)
	cmd.Dir = spec.Dir
	cmd.Env = safeEnvironment(spec.Env)
	cmd.WaitDelay = pipeWaitDelay
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var output boundedBuffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return Result{}, fmt.Errorf("runner: stdin pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("runner: start: %w", err)
	}
	pid := cmd.Process.Pid
	go func() {
		defer stdin.Close()
		_, _ = io.WriteString(stdin, spec.Input)
	}()

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	cancelled := false
	var waitErr error
	select {
	case waitErr = <-done:
	case <-ctx.Done():
		cancelled = true
		terminateGroup(pid)
		select {
		case waitErr = <-done:
		case <-time.After(250 * time.Millisecond):
			killGroup(pid)
			waitErr = <-done
		}
	}
	clean := groupGone(pid)
	truncated := output.n > maxOutput
	redactedOutput := redact(output.b.String(), spec.Env)
	// A secret can straddle the output limit. Dropping all captured output for
	// a truncated invocation prevents a partial value from escaping.
	if truncated && len(spec.Env) > 0 {
		redactedOutput = ""
	}
	result := Result{Output: redactedOutput, Clean: clean, Truncated: truncated}
	if !clean {
		return result, errors.New("runner: owned process group did not close")
	}
	if cancelled {
		return result, ctx.Err()
	}
	if waitErr != nil {
		return result, waitErr
	}
	return result, nil
}

func safeEnvironment(allow []string) []string {
	wanted := map[string]bool{"PATH": true, "HOME": true, "LANG": true, "LC_ALL": true, "TMPDIR": true, "TERM": true}
	for _, name := range allow {
		if validName(name) && !strings.HasPrefix(name, "GIT_") {
			wanted[name] = true
		}
	}
	values := map[string]string{}
	for _, item := range os.Environ() {
		key, value, ok := strings.Cut(item, "=")
		if ok && wanted[key] {
			values[key] = value
		}
	}
	out := make([]string, 0, len(values))
	for key, value := range values {
		out = append(out, key+"="+value)
	}
	return out
}

func validName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		if !(r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || i > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

func redact(value string, names []string) string {
	for _, name := range names {
		for _, item := range os.Environ() {
			key, val, ok := strings.Cut(item, "=")
			if ok && key == name && val != "" {
				value = strings.ReplaceAll(value, val, "[REDACTED]")
			}
		}
	}
	return value
}

func terminateGroup(pid int) { _ = syscall.Kill(-pid, syscall.SIGTERM) }
func killGroup(pid int)      { _ = syscall.Kill(-pid, syscall.SIGKILL) }

func groupGone(pid int) bool {
	err := syscall.Kill(-pid, 0)
	if err == nil {
		return false
	}
	return errors.Is(err, syscall.ESRCH)
}
