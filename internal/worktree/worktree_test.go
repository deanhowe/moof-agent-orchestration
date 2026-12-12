package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func gitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.CommandContext(context.Background(), "git", append([]string{"-C", dir}, args...)...)
	c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid")
	b, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, b)
	}
	return string(b)
}
func setupRepo(t *testing.T) (Repo, string) {
	t.Helper()
	root := t.TempDir()
	gitTest(t, root, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(root, "README"), []byte("base\n"), 0644)
	gitTest(t, root, "add", "README")
	gitTest(t, root, "commit", "-qm", "base")
	r := Repo{Root: root, Dir: filepath.Join(t.TempDir(), "lanes"), Branch: "main"}
	return r, gitTest(t, root, "rev-parse", "main")[:40]
}
func TestPrepareInspectMerge(t *testing.T) {
	r, base := setupRepo(t)
	dir, got, err := r.Prepare("codex")
	if err != nil {
		t.Fatal(err)
	}
	if got != base {
		t.Fatalf("base %q != %q", got, base)
	}
	os.WriteFile(filepath.Join(dir, "README"), []byte("candidate\n"), 0644)
	gitTest(t, dir, "add", "README")
	gitTest(t, dir, "commit", "-qm", "candidate")
	candidate, err := r.Inspect("codex", base, false, []string{"README"})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Merge("codex", base, candidate); err != nil {
		t.Fatal(err)
	}
	head, err := r.Head()
	if err != nil || head != candidate {
		t.Fatalf("head %s %v", head, err)
	}
}
func TestInspectRejectsUntrackedAndDotEnv(t *testing.T) {
	r, base := setupRepo(t)
	dir, _, err := r.Prepare("review")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, ".env"), []byte("x"), 0644)
	if _, err := r.Inspect("review", base, false, nil); err == nil {
		t.Fatal("expected dirty worktree rejection")
	}
	os.Remove(filepath.Join(dir, ".env"))
	os.WriteFile(filepath.Join(dir, ".env.test"), []byte("x"), 0644)
	gitTest(t, dir, "add", ".env.test")
	gitTest(t, dir, "commit", "-qm", "secret")
	if _, err := r.Inspect("review", base, false, nil); err == nil {
		t.Fatal("expected secret rejection")
	}
}
func TestReadOnlyRequiresExactBase(t *testing.T) {
	r, base := setupRepo(t)
	if _, _, err := r.Prepare("kiro"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Inspect("kiro", base, true, nil); err != nil {
		t.Fatal(err)
	}
}

func TestRejectForeignCheckoutAndUnmergedReuse(t *testing.T) {
	r, base := setupRepo(t)
	other := filepath.Join(r.Dir, "foreign")
	if err := os.MkdirAll(other, 0700); err != nil {
		t.Fatal(err)
	}
	gitTest(t, other, "init", "-q", "-b", "agents/foreign")
	gitTest(t, other, "commit", "--allow-empty", "-qm", "unrelated")
	if _, _, err := r.Prepare("foreign"); err == nil {
		t.Fatal("accepted another repository")
	}
	dir, _, err := r.Prepare("writer")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "extra"), []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, dir, "add", "extra")
	gitTest(t, dir, "commit", "-qm", "unreviewed")
	if _, _, err = r.Prepare("writer"); err == nil {
		t.Fatal("reused checkout with pending changes")
	}
	gitTest(t, dir, "rm", "-q", "extra")
	if err = os.WriteFile(filepath.Join(dir, "README"), []byte("new\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, dir, "commit", "-qam", "finish")
	if _, err = r.Inspect("writer", base, false, []string{"README"}); err == nil {
		t.Fatal("missed intermediate file")
	}
}

func TestMovedBaseBlocksMerge(t *testing.T) {
	r, base := setupRepo(t)
	dir, _, err := r.Prepare("writer")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "README"), []byte("new\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, dir, "commit", "-qam", "update")
	candidate, err := r.Inspect("writer", base, false, []string{"README"})
	if err != nil {
		t.Fatal(err)
	}
	gitTest(t, r.Root, "commit", "--allow-empty", "-qm", "other")
	if r.Merge("writer", base, candidate) == nil {
		t.Fatal("merged onto a moved base")
	}
}
