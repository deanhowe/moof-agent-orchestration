package queue

import (
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func store(t *testing.T) Store {
	t.Helper()
	return Store{Path: filepath.Join(t.TempDir(), "queue.db")}
}
func TestDurableAndOrdered(t *testing.T) {
	s := store(t)
	a, _ := s.Add("codex", "one")
	b, _ := s.Add("codex", "two")
	x, e := s.List()
	if e != nil || len(x) != 2 || x[0].ID != a || x[1].ID != b {
		t.Fatalf("list=%v err=%v", x, e)
	}
	if _, e = s.Get(a); e != nil {
		t.Fatal(e)
	}
}
func TestContractAndCompetingClaims(t *testing.T) {
	s := store(t)
	id, e := s.Add("grok", "triage", "sha256:abc")
	if e != nil {
		t.Fatal(e)
	}
	j, e := s.Get(id)
	if e != nil || j.Contract != "sha256:abc" {
		t.Fatalf("contract=%q err=%v", j.Contract, e)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins, errs := 0, 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			j, e := s.Claim("grok", "worker", time.Minute)
			mu.Lock()
			defer mu.Unlock()
			if e != nil {
				errs++
			}
			if j != nil {
				wins++
			}
		}(i)
	}
	wg.Wait()
	if wins != 1 || errs != 0 {
		t.Fatalf("wins=%d errs=%d", wins, errs)
	}
}
func TestClaimTokenLeaseAndReview(t *testing.T) {
	s := store(t)
	id, _ := s.Add("codex", "read")
	j, _ := s.Claim("codex", "worker", time.Minute)
	if j == nil || j.ID != id {
		t.Fatal(j)
	}
	if x, _ := s.Claim("codex", "other", time.Minute); x != nil {
		t.Fatal("lane was not exclusive")
	}
	if ok, _ := s.Owns(id, j.Token); !ok {
		t.Fatal("claim not owned")
	}
	if s.Finish(id, "bad", Outcome{State: Succeeded}) == nil {
		t.Fatal("stale token accepted")
	}
	if e := s.Finish(id, j.Token, Outcome{State: Review, Candidate: "a"}); e != nil {
		t.Fatal(e)
	}
	if e := s.MarkMerged(id, "a"); e != nil {
		t.Fatal(e)
	}
}
func TestExpiryRequiresResolution(t *testing.T) {
	s := store(t)
	id, _ := s.Add("kiro", "bounded")
	j, _ := s.Claim("kiro", "worker", time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	n, _ := s.Expire()
	if n != 1 {
		t.Fatal(n)
	}
	if s.Finish(id, j.Token, Outcome{State: Succeeded}) == nil {
		t.Fatal("expired result accepted")
	}
	if e := s.Resolve(id, true); e != nil {
		t.Fatal(e)
	}
	if j, _ := s.Claim("kiro", "worker2", time.Minute); j == nil {
		t.Fatal("retry not queued")
	}
}
func TestCancellationBeforeAndAfterClaim(t *testing.T) {
	s := store(t)
	a, _ := s.Add("cursor", "queued")
	if st, _ := s.Cancel(a); st != Cancelled {
		t.Fatal(st)
	}
	b, _ := s.Add("cursor", "running")
	j, _ := s.Claim("cursor", "worker", time.Minute)
	if st, _ := s.Cancel(b); st != Cancelling {
		t.Fatal(st)
	}
	if ok, _ := s.Owns(b, j.Token); !ok {
		t.Fatal("cancelled claim lost ownership")
	}
	if e := s.Finish(b, j.Token, Outcome{State: Cancelled}); e != nil {
		t.Fatal(e)
	}
}

func TestCancelRacingCompletionAndStaleResults(t *testing.T) {
	s := store(t)
	id, err := s.Add("reviewer", "read")
	if err != nil {
		t.Fatal(err)
	}
	j, err := s.Claim("reviewer", "old", time.Minute)
	if err != nil || j == nil {
		t.Fatal(err)
	}
	if _, err = s.Cancel(id); err != nil {
		t.Fatal(err)
	}
	if err = s.Finish(id, j.Token, Outcome{State: Succeeded}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(id)
	if err != nil || got.State != Held {
		t.Fatalf("expected held: %+v %v", got, err)
	}
	if err = s.Resolve(id, true); err != nil {
		t.Fatal(err)
	}
	next, err := s.Claim("reviewer", "new", time.Minute)
	if err != nil || next == nil {
		t.Fatal(err)
	}
	if err = s.Finish(id, j.Token, Outcome{State: Succeeded}); err == nil {
		t.Fatal("old result accepted")
	}
	if ok, err := s.Owns(id, next.Token); err != nil || !ok {
		t.Fatal("successor lost claim")
	}
}
