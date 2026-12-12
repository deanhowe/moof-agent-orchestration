package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"moof-agent-orchestration/internal/engine"
	"moof-agent-orchestration/internal/queue"
)

// demo uses fixed local commands in a fresh repository. It never runs on
// the caller's checkout or contacts an external model.
func demo(parent context.Context) error {
	root, err := os.MkdirTemp("", "moof-demo-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	ctx, cancel := context.WithTimeout(parent, 60*time.Second)
	defer cancel()
	git := func(args ...string) error {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = root
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("demo git: %w: %s", err, out)
		}
		return nil
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"}, {"config", "user.name", "Demo"}, {"config", "user.email", "demo@example.invalid"},
		{"config", "core.hooksPath", "/dev/null"}, {"config", "commit.gpgSign", "false"},
	} {
		if err := git(args...); err != nil {
			return err
		}
	}
	file := filepath.Join(root, "retries.txt")
	if err = os.WriteFile(file, []byte("2\n"), 0600); err != nil {
		return err
	}
	if err = git("add", "--", "retries.txt"); err != nil {
		return err
	}
	if err = git("commit", "-qm", "Set two retries"); err != nil {
		return err
	}
	cfg := engine.Config{Branch: "main", Parallel: 2, TimeoutSeconds: 30, Lanes: map[string]engine.Lane{
		"reader": {Mode: "read", Adapter: "stdio", Command: []string{"git", "show", "HEAD:retries.txt"}},
		"writer": {Mode: "write", Adapter: "stdio", Paths: []string{"retries.txt"},
			Command: []string{"sh", "-ec", `read -r n; test "$n" = 3; printf '3\n' > retries.txt; git add -- retries.txt; git commit -qm 'Allow three retries'; echo 'Changed retry limit'`},
			Check:   []string{"sh", "-ec", `printf '3\n' | cmp - retries.txt`}},
	}}
	if err = initProject(root, cfg); err != nil {
		return err
	}
	e, err := engine.Open(root)
	if err != nil {
		return err
	}
	reader, err := e.Add("reader", "Report the current retry limit")
	if err != nil {
		return err
	}
	writer, err := e.Add("writer", "3")
	if err != nil {
		return err
	}
	if err = e.Run(ctx, func(s string) { fmt.Println(s) }); err != nil {
		return err
	}
	a, err := e.Store.Get(reader)
	if err != nil {
		return err
	}
	b, err := e.Store.Get(writer)
	if err != nil {
		return err
	}
	original, err := os.ReadFile(file)
	if err != nil || string(original) != "2\n" || a.State != queue.Succeeded || a.Result != "2\n" || b.State != queue.Review {
		return errors.New("demo failed its isolation check")
	}
	fmt.Println("Reader and main still see 2. Verified writer candidate contains 3.")
	if err = e.Decide(ctx, writer, b.Candidate); err != nil {
		return err
	}
	merged, err := os.ReadFile(file)
	if err != nil || string(merged) != "3\n" {
		return errors.New("demo merge check failed")
	}
	fmt.Println("Demo approved the exact commit in the disposable repository. Main now has 3.")
	return nil
}
