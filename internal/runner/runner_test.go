package runner

import (
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRunUsesArgvAndBoundsOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix process groups are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	result, err := Run(ctx, Spec{Command: []string{"/bin/sh", "-c", "printf '%s' \"$1\"", "runner", "hello"}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != "hello" || !result.Clean || result.Truncated {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestRunRedactsAllowedEnvironmentValue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix process groups are required")
	}
	const name, value = "RUNNER_TEST_SECRET", "secret-value-42"
	if err := os.Setenv(name, value); err != nil {
		t.Fatal(err)
	}
	defer os.Unsetenv(name)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	result, err := Run(ctx, Spec{Command: []string{"/bin/sh", "-c", "printf '%s' \"$RUNNER_TEST_SECRET\""}, Env: []string{name}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(result.Output, value) || result.Output != "[REDACTED]" {
		t.Fatalf("secret leaked: %+v", result)
	}
}

func TestRunCancellationOwnsGroup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix process groups are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	result, err := Run(ctx, Spec{Command: []string{"/bin/sh", "-c", "sleep 5"}})
	if err == nil || !result.Clean {
		t.Fatalf("expected cancellation with verified cleanup: result=%+v err=%v", result, err)
	}
}

func TestRunRejectsEmptyCommand(t *testing.T) {
	if _, err := Run(context.Background(), Spec{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestRunPreCancelledDoesNotLaunch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix process groups are required")
	}
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Run(ctx, Spec{Command: []string{"/bin/sh", "-c", "touch launched"}, Dir: dir})
	if err == nil {
		t.Fatal("expected cancellation")
	}
	if _, statErr := os.Stat(dir + "/launched"); !os.IsNotExist(statErr) {
		t.Fatalf("pre-cancelled command launched: stat error=%v", statErr)
	}
}

func TestRunDropsTruncatedAllowedOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix process groups are required")
	}
	const name, value = "RUNNER_TRUNCATED_SECRET", "secret-value-43"
	if err := os.Setenv(name, value); err != nil {
		t.Fatal(err)
	}
	defer os.Unsetenv(name)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	result, err := Run(ctx, Spec{Command: []string{"/bin/sh", "-c", "head -c 40000 /dev/zero; printf '%s' \"$RUNNER_TRUNCATED_SECRET\""}, Env: []string{name}})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Truncated || result.Output != "" || strings.Contains(result.Output, value) {
		t.Fatalf("truncated output was not discarded safely: %+v", result)
	}
}
