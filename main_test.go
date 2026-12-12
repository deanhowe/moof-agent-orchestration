package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"moof-agent-orchestration/internal/engine"
)

func TestDisposableDemo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := run(context.Background(), []string{"demo"}); err != nil {
		t.Fatal(err)
	}
}

func TestCLIQueue(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "seed"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git: %s: %v", out, err)
		}
	}
	call := func(args ...string) error { return run(context.Background(), args) }
	if err := call("init"); err != nil {
		t.Fatal(err)
	}
	if err := call("init"); err == nil {
		t.Fatal("overwrote an existing operator configuration")
	}
	if err := call("status"); err != nil {
		t.Fatal(err)
	}
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	e, err := engine.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(e.Store.Path); !os.IsNotExist(err) {
		t.Fatal("status created a queue")
	}
	if err := call("add", "history", "Inspect the last commit"); err != nil {
		t.Fatal(err)
	}
	if err := call("cancel", "1"); err != nil {
		t.Fatal(err)
	}
	j, err := e.Store.Get(1)
	if err != nil || j.State != "cancelled" {
		t.Fatalf("queued cancellation: %v %v", j.State, err)
	}
	if err := call("merge", "1", "bad"); err == nil {
		t.Fatal("merged a cancelled job")
	}
	if err := call("show", "1"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(e.StateDir, "queue.db")); err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("job database should be private")
	}
}
