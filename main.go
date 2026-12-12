// Command moof-agents runs a local work queue from the lead Git checkout.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"moof-agent-orchestration/internal/engine"
	"moof-agent-orchestration/internal/worktree"
)

const help = `moof-agents — local agent orchestration

  demo                      Run an offline two-lane Git exercise
  init [branch]             Create private configuration (default main)
  add LANE PROMPT           Queue an assignment, or use - to read stdin
  run                       Dispatch one wave of eligible jobs
  serve                     Poll until interrupted
  status                    List job states and candidate IDs
  show ID                   Print the prompt and captured result as JSON
  cancel ID                 Request cancellation of the current attempt
  merge ID FULL_COMMIT      Approve, recheck and fast-forward locally
  reject ID                 Hold a candidate without changing its files
  resolve ID fail|retry     Reconcile held work after manual inspection

Run in the lead checkout. Configuration lives in .git/moof-agents/config.json.
Only use trusted commands and repositories. A Git worktree is not a sandbox.`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "moof-agents:", err)
		os.Exit(1)
	}
}

func initProject(root string, c engine.Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	r := worktree.Repo{Root: root, Branch: c.Branch}
	if _, err := r.Head(); err != nil {
		return fmt.Errorf("use the root of a committed %s checkout: %w", c.Branch, err)
	}
	dir := filepath.Join(root, ".git", "moof-agents")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "config.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	err = enc.Encode(c)
	return errors.Join(err, f.Close())
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(help)
		return nil
	}
	bad := errors.New("invalid arguments, see moof-agents help")
	cmd := args[0]
	if cmd == "demo" && len(args) == 1 {
		return demo(ctx)
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	if cmd == "init" {
		if len(args) > 2 {
			return bad
		}
		branch := "main"
		if len(args) == 2 {
			branch = args[1]
		}
		c := engine.Config{Branch: branch, Parallel: 2, TimeoutSeconds: 120, MinFree: 20, Lanes: map[string]engine.Lane{
			"history": {Mode: "read", Adapter: "stdio", Command: []string{"git", "log", "-1", "--format=%h %s"}},
		}}
		if err := initProject(root, c); err != nil {
			return err
		}
		fmt.Println("Created .git/moof-agents/config.json with a local history reader.")
		return nil
	}
	e, err := engine.Open(root)
	if err != nil {
		return err
	}
	report := func(msg string) { fmt.Println(msg) }
	switch cmd {
	case "add":
		if len(args) != 3 {
			return bad
		}
		prompt := args[2]
		if prompt == "-" {
			b, err := io.ReadAll(io.LimitReader(os.Stdin, 65537))
			if err != nil {
				return err
			}
			prompt = string(b)
		}
		id, err := e.Add(args[1], prompt)
		if err == nil {
			fmt.Println(id)
		}
		return err
	case "run", "serve":
		if len(args) != 1 {
			return bad
		}
		for {
			if err = e.Run(ctx, report); cmd == "run" {
				return err
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(2 * time.Second):
			}
			// Reload trusted operator configuration between waves.
			e, err = engine.Open(root)
			if err != nil {
				return err
			}
		}
	case "status":
		if len(args) != 1 {
			return bad
		}
		if _, err := os.Stat(e.Store.Path); os.IsNotExist(err) {
			fmt.Println("No jobs yet.")
			return nil
		}
		jobs, err := e.Store.List()
		if err != nil {
			return err
		}
		fmt.Println("ID\tLANE\tSTATE\tCANDIDATE / REASON")
		for _, j := range jobs {
			detail := j.Candidate
			if j.Reason != "" {
				detail = strconv.Quote(j.Reason)
			}
			if j.State == "succeeded" {
				detail = ""
			}
			fmt.Printf("%d\t%s\t%s\t%s\n", j.ID, j.Lane, j.State, detail)
		}
		return nil
	}
	if len(args) < 2 {
		return bad
	}
	id, err := strconv.Atoi(args[1])
	if err != nil || id < 1 {
		return bad
	}
	switch cmd {
	case "merge":
		if len(args) != 3 || strings.TrimSpace(args[2]) == "" {
			return bad
		}
		if err := e.Decide(ctx, id, args[2]); err != nil {
			return err
		}
		fmt.Println("Merged", args[2])
		return nil
	case "resolve":
		if len(args) != 3 || (args[2] != "retry" && args[2] != "fail") {
			return bad
		}
		return e.Store.Resolve(id, args[2] == "retry")
	}
	if len(args) != 2 {
		return bad
	}
	switch cmd {
	case "show":
		j, err := e.Store.Get(id)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]any{
			"id": j.ID, "lane": j.Lane, "state": j.State, "prompt": j.Prompt, "result": j.Result,
			"base": j.Base, "candidate": j.Candidate, "reason": j.Reason,
		})
	case "cancel":
		state, err := e.Store.Cancel(id)
		if err == nil {
			fmt.Println(state)
		}
		return err
	case "reject":
		return e.Decide(ctx, id, "")
	}
	return bad
}
