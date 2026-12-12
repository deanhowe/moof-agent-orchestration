package engine

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func testRepo(t *testing.T, lane Lane) (*Engine, string) {
	t.Helper()
	root := t.TempDir()
	gitTest(t, root, "init", "-q", "-b", "main")
	gitTest(t, root, "config", "user.name", "Test Lead")
	gitTest(t, root, "config", "user.email", "lead@example.invalid")
	if err := os.WriteFile(filepath.Join(root, "retries.txt"), []byte("2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, root, "add", "retries.txt")
	gitTest(t, root, "commit", "-qm", "initial")
	state := filepath.Join(root, ".git", "moof-agents")
	if err := os.MkdirAll(state, 0700); err != nil {
		t.Fatal(err)
	}
	c := Config{Branch: "main", Parallel: 1, TimeoutSeconds: 5, MinFree: 0, Lanes: map[string]Lane{"lane": lane}}
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "config.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	e, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return e, root
}

func runEngine(t *testing.T, e *Engine) {
	t.Helper()
	if err := e.Run(context.Background(), func(string) {}); err != nil {
		t.Fatal(err)
	}
}

func TestEngineReadAndWriteApproval(t *testing.T) {
	e, root := testRepo(t, Lane{Mode: "read", Adapter: "stdio", Command: []string{"/bin/sh", "-c", "printf read-ok"}})
	id, err := e.Add("lane", "read this")
	if err != nil {
		t.Fatal(err)
	}
	runEngine(t, e)
	j, err := e.Store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if j.State != "succeeded" || j.Result != "read-ok" || j.Base == "" || j.Candidate != j.Base {
		t.Fatalf("unexpected read result: %+v", j)
	}

	e, root = testRepo(t, Lane{Mode: "write", Adapter: "stdio", Paths: []string{"retries.txt"}, Check: []string{"/bin/sh", "-c", "test \"$(cat retries.txt)\" = 3"}, Command: []string{"/bin/sh", "-c", "printf 3 > retries.txt; git add retries.txt; git commit -qm changed; printf changed"}})
	id, err = e.Add("lane", "change retries")
	if err != nil {
		t.Fatal(err)
	}
	runEngine(t, e)
	j, err = e.Store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if j.State != "review" || len(j.Candidate) != 40 {
		t.Fatalf("expected review candidate: %+v", j)
	}
	base := j.Base
	if err := e.Decide(context.Background(), id, j.Candidate); err != nil {
		t.Fatal(err)
	}
	j, err = e.Store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if j.State != "merged" || gitTest(t, root, "rev-parse", "HEAD") != j.Candidate || base == "" {
		t.Fatalf("merge was not exact: %+v", j)
	}
}

func TestEngineRejectsUnsafeWriterAndFailedCheck(t *testing.T) {
	unsafe := Config{Branch: "main", Parallel: 1, TimeoutSeconds: 5, Lanes: map[string]Lane{"lane": {Mode: "write", Adapter: "stdio", Paths: []string{".env"}, Check: []string{"/usr/bin/true"}, Command: []string{"/usr/bin/true"}}}}
	if err := unsafe.Validate(); err == nil {
		t.Fatal("unsafe .env path accepted")
	}
	e, _ := testRepo(t, Lane{Mode: "write", Adapter: "stdio", Paths: []string{"retries.txt"}, Check: []string{"/usr/bin/false"}, Command: []string{"/bin/sh", "-c", "printf 3 > retries.txt; git add retries.txt; git commit -qm changed"}})
	id, err := e.Add("lane", "failed check")
	if err != nil {
		t.Fatal(err)
	}
	runErr := e.Run(context.Background(), func(s string) { t.Log(s) })
	jj, _ := e.Store.Get(id)
	if runErr == nil {
		t.Fatalf("failed check accepted: state=%s reason=%s", jj.State, jj.Reason)
	}
	j, err := e.Store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if j.State != "held" {
		t.Fatalf("failed check should hold: %+v", j)
	}
}

func TestEngineHoldsStaleContractAndJSONMismatch(t *testing.T) {
	e, _ := testRepo(t, Lane{Mode: "read", Adapter: "stdio", Command: []string{"/usr/bin/true"}})
	id, err := e.Add("lane", "old policy")
	if err != nil {
		t.Fatal(err)
	}
	e.Config.Lanes["lane"] = Lane{Mode: "read", Adapter: "stdio", Command: []string{"/usr/bin/true"}, Env: []string{"PATH"}}
	runErr := e.Run(context.Background(), func(s string) { t.Log(s) })
	jj, _ := e.Store.Get(id)
	if runErr == nil {
		t.Fatalf("stale policy accepted: state=%s reason=%s", jj.State, jj.Reason)
	}
	j, err := e.Store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if j.State != "held" || !strings.Contains(j.Reason, "policy changed") {
		t.Fatalf("stale policy not held: %+v", j)
	}

	e, _ = testRepo(t, Lane{Mode: "read", Adapter: "json", Command: []string{"/bin/sh", "-c", "printf '{\"id\":999,\"result\":\"wrong\"}'"}})
	id, err = e.Add("lane", "json id")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Run(context.Background(), func(string) {}); err == nil {
		t.Fatal("mismatched JSON ID accepted")
	}
	j, err = e.Store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if j.State != "failed" || !strings.Contains(j.Reason, "invalid JSON reply") {
		t.Fatalf("JSON mismatch did not fail: %+v", j)
	}
}

func TestEngineNeverCreatesEnvFiles(t *testing.T) {
	e, root := testRepo(t, Lane{Mode: "read", Adapter: "stdio", Command: []string{"/usr/bin/true"}})
	_, err := e.Add("lane", "safe")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".env") {
			t.Fatalf("unexpected env file %s", entry.Name())
		}
	}
}

func TestJSONBridgeAndEnvironment(t *testing.T) {
	t.Setenv("TEST_GRANT", "granted-fixture")
	t.Setenv("TEST_UNRELATED", "excluded-fixture")
	e, _ := testRepo(t, Lane{Mode: "read", Adapter: "json", Env: []string{"TEST_GRANT"},
		Command: []string{"sh", "-ec", `read -r request
  test "$request" = '{"id":1,"mode":"read","prompt":"hello"}'
  test -z "${TEST_UNRELATED-}"
  printf '{"id":1,"result":"%s"}' "$TEST_GRANT"`}})
	id, err := e.Add("lane", "hello")
	if err != nil {
		t.Fatal(err)
	}
	runEngine(t, e)
	j, err := e.Store.Get(id)
	if err != nil || j.Result != "[REDACTED]" || j.State != "succeeded" {
		t.Fatalf("reply not filtered or unexpected outcome: %v", err)
	}
}

func TestReservedPathSegments(t *testing.T) {
	for _, path := range []string{"src/.git/config", "a/.env.test", "../outside", ".Git/HEAD"} {
		c := Config{Branch: "main", Parallel: 1, TimeoutSeconds: 10, Lanes: map[string]Lane{
			"writer": {Mode: "write", Adapter: "stdio", Command: []string{"true"}, Check: []string{"true"}, Paths: []string{path}},
		}}
		if c.Validate() == nil {
			t.Fatalf("accepted path %s", path)
		}
	}
}
