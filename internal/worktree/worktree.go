// Package worktree provides fail-closed local Git worktree operations.
package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type Repo struct{ Root, Dir, Branch string }

var laneName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func (r Repo) run(ctx context.Context, dir string, args ...string) (string, error) {
	b, err := r.runBytes(ctx, dir, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func (r Repo) runBytes(ctx context.Context, dir string, args ...string) ([]byte, error) {
	if dir == "" {
		dir = r.Root
	}
	c := command(ctx, dir, args...)
	b, err := c.Output()
	if err != nil {
		return nil, fmt.Errorf("git -C %s %s: %w", dir, strings.Join(args, " "), err)
	}
	return b, nil
}

func command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	env := os.Environ()
	filtered := env[:0]
	for _, v := range env {
		if !strings.HasPrefix(v, "GIT_") {
			filtered = append(filtered, v)
		}
	}
	c.Env = append(filtered, "GIT_TERMINAL_PROMPT=0", "GIT_NO_REPLACE_OBJECTS=1")
	return c
}

func (r Repo) valid(ctx context.Context) error {
	if err := exactDirectory(r.Root); err != nil {
		return err
	}
	root, err := r.run(ctx, r.Root, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	a, _ := filepath.Abs(r.Root)
	b, _ := filepath.Abs(root)
	aa, _ := filepath.EvalSymlinks(a)
	bb, _ := filepath.EvalSymlinks(b)
	if aa != bb {
		return fmt.Errorf("repository root mismatch: %s", root)
	}
	if r.Branch == "" {
		return errors.New("branch is required")
	}
	branch, err := r.run(ctx, r.Root, "symbolic-ref", "--short", "HEAD")
	if err != nil || branch != r.Branch {
		return fmt.Errorf("lead is not on branch %q", r.Branch)
	}
	refHead, err := r.run(ctx, r.Root, "rev-parse", "HEAD")
	refBranch, err2 := r.run(ctx, r.Root, "rev-parse", "refs/heads/"+r.Branch)
	if err != nil || err2 != nil || refHead != refBranch {
		return errors.New("lead HEAD is not the exact branch tip")
	}
	return r.checkDirectory(ctx, r.Root)
}

// A matching branch name alone cannot establish that this is our worktree.
func (r Repo) checkDirectory(ctx context.Context, dir string) error {
	if err := exactDirectory(dir); err != nil {
		return err
	}
	if err := exactDirectory(filepath.Dir(dir)); err != nil && dir != r.Root {
		return err
	}
	for _, check := range []struct{ arg, path string }{
		{"--show-toplevel", dir}, {"--git-common-dir", filepath.Join(r.Root, ".git")},
	} {
		got, err := r.run(ctx, dir, "rev-parse", "--path-format=absolute", check.arg)
		if err != nil {
			return err
		}
		a, err := os.Stat(got)
		if err != nil {
			return err
		}
		b, err := os.Stat(check.path)
		if err != nil {
			return err
		}
		if !os.SameFile(a, b) {
			return fmt.Errorf("checkout mismatch for %s", check.arg)
		}
	}
	return nil
}

func exactDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("expected a real directory")
	}
	return nil
}

func clean(ctx context.Context, dir string) error {
	s, err := command(ctx, dir, "status", "--porcelain=v1", "--untracked-files=all").Output()
	if err != nil {
		return err
	}
	if len(s) != 0 {
		return fmt.Errorf("worktree is dirty: %s", strings.TrimSpace(string(s)))
	}
	return nil
}

func (r Repo) Head() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.valid(ctx); err != nil {
		return "", err
	}
	return r.run(ctx, r.Root, "rev-parse", "HEAD")
}

func (r Repo) Prepare(lane string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := r.valid(ctx); err != nil {
		return "", "", err
	}
	if !laneName.MatchString(lane) {
		return "", "", errors.New("invalid lane")
	}
	rootDir, _ := filepath.Abs(r.Root)
	parent, _ := filepath.Abs(r.Dir)
	if r.Dir == "" {
		return "", "", errors.New("worktree directory is required")
	}
	if err := os.MkdirAll(parent, 0755); err != nil {
		return "", "", err
	}
	if err := exactDirectory(parent); err != nil {
		return "", "", err
	}
	dir := filepath.Join(parent, lane)
	base, err := r.run(ctx, rootDir, "rev-parse", "HEAD")
	if err != nil {
		return "", "", err
	}
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		if _, err = r.run(ctx, rootDir, "worktree", "add", "-b", "agents/"+lane, dir, base); err != nil {
			return "", "", err
		}
	} else if err != nil {
		return "", "", err
	}
	if err := r.checkDirectory(ctx, dir); err != nil {
		return "", "", err
	}
	if err := clean(ctx, dir); err != nil {
		return "", "", err
	}
	branch, err := r.run(ctx, dir, "branch", "--show-current")
	if err != nil || branch != "agents/"+lane {
		return "", "", fmt.Errorf("unexpected worktree branch")
	}
	laneHead, err := r.run(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return "", "", err
	}
	if laneHead != base {
		if _, e := r.run(ctx, dir, "merge-base", "--is-ancestor", laneHead, base); e != nil {
			return "", "", errors.New("lane has unmerged commits")
		}
	}
	// Bring a clean, previously used lane forward only by fast-forward.
	if _, err = r.run(ctx, dir, "merge", "--ff-only", base); err != nil {
		return "", "", err
	}
	if got, e := r.run(ctx, dir, "rev-parse", "HEAD"); e != nil || got != base {
		return "", "", errors.New("lane did not remain at exact base")
	}
	return dir, base, nil
}

func (r Repo) Inspect(lane, base string, readOnly bool, allowed []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !laneName.MatchString(lane) {
		return "", errors.New("invalid lane")
	}
	dir := filepath.Join(r.Dir, lane)
	if err := r.checkDirectory(ctx, dir); err != nil {
		return "", err
	}
	if err := clean(ctx, dir); err != nil {
		return "", err
	}
	branch, err := r.run(ctx, dir, "branch", "--show-current")
	if err != nil || branch != "agents/"+lane {
		return "", errors.New("unexpected worktree branch")
	}
	head, err := r.run(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	if readOnly && head != base {
		return "", errors.New("read-only worktree changed")
	}
	if !readOnly && head == base {
		return "", errors.New("no candidate commit")
	}
	if _, err = r.run(ctx, dir, "merge-base", "--is-ancestor", base, head); err != nil {
		return "", errors.New("candidate is not based on assigned base")
	}
	if out, err := r.run(ctx, dir, "rev-list", "--merges", base+".."+head); err != nil || out != "" {
		return "", errors.New("merge commits are not accepted")
	}
	if _, err = r.run(ctx, dir, "diff", "--check", base, head); err != nil {
		return "", errors.New("diff check failed")
	}
	paths, err := changedPaths(ctx, r, dir, base, head)
	if err != nil {
		return "", err
	}
	allow := map[string]bool{}
	for _, p := range allowed {
		allow[filepath.Clean(p)] = true
	}
	for _, p := range paths {
		if strings.HasPrefix(filepath.Base(p), ".env") {
			return "", errors.New("secret file is not allowed")
		}
		if len(allow) > 0 && !allow[p] {
			return "", fmt.Errorf("path outside assignment: %s", p)
		}
	}
	if !readOnly && (len(paths) == 0 || command(ctx, dir, "diff", "--quiet", base, head).Run() == nil) {
		return "", errors.New("candidate has no file changes")
	}
	return head, nil
}

func changedPaths(ctx context.Context, r Repo, dir, base, head string) ([]string, error) {
	commits, err := r.run(ctx, dir, "rev-list", "--reverse", base+".."+head)
	if err != nil {
		return nil, err
	}
	var all []string
	for _, commit := range strings.Fields(commits) {
		b, err := r.runBytes(ctx, dir, "diff-tree", "--no-commit-id", "--name-only", "-r", "-z", "--no-renames", commit)
		if err != nil {
			return nil, err
		}
		for _, p := range strings.Split(string(b), "\x00") {
			if p != "" {
				all = append(all, p)
			}
		}
	}
	return all, nil
}

func (r Repo) Merge(lane, base, candidate string) error {
	if !laneName.MatchString(lane) || base == candidate {
		return errors.New("invalid merge request")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := r.valid(ctx); err != nil {
		return err
	}
	if err := clean(ctx, r.Root); err != nil {
		return err
	}
	head, err := r.run(ctx, r.Root, "rev-parse", "HEAD")
	if err != nil || head != base {
		return errors.New("lead moved since verification")
	}
	dir := filepath.Join(r.Dir, lane)
	if err := r.checkDirectory(ctx, dir); err != nil {
		return err
	}
	if err := clean(ctx, dir); err != nil {
		return err
	}
	got, err := r.run(ctx, dir, "rev-parse", "HEAD")
	if err != nil || got != candidate {
		return errors.New("candidate changed")
	}
	branch, err := r.run(ctx, dir, "symbolic-ref", "--short", "HEAD")
	if err != nil || branch != "agents/"+lane {
		return errors.New("unexpected candidate branch")
	}
	if _, err = r.run(ctx, dir, "merge-base", "--is-ancestor", base, candidate); err != nil {
		return errors.New("candidate is not based on base")
	}
	if _, err = r.run(ctx, r.Root, "merge", "--ff-only", candidate); err != nil {
		return err
	}
	tip, err := r.run(ctx, r.Root, "rev-parse", "HEAD")
	if err != nil || tip != candidate {
		return errors.New("merge did not finish at approved commit")
	}
	return clean(ctx, r.Root)
}
