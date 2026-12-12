package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"moof-agent-orchestration/internal/queue"
	"moof-agent-orchestration/internal/worktree"
)

type Engine struct {
	Config   Config
	Store    queue.Store
	Repo     worktree.Repo
	StateDir string
}

// Open only accepts the main checkout, never a lane's linked worktree.
func Open(root string) (*Engine, error) {
	state := filepath.Join(root, ".git", "moof-agents")
	data, err := os.ReadFile(filepath.Join(state, "config.json"))
	if err != nil {
		return nil, fmt.Errorf("open local configuration (run init in the lead checkout): %w", err)
	}
	var c Config
	if err := Decode(data, &c); err != nil {
		return nil, fmt.Errorf("config.json: %w", err)
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &Engine{Config: c, Store: queue.Store{Path: filepath.Join(state, "queue.db")},
		Repo: worktree.Repo{Root: root, Dir: filepath.Join(state, "trees"), Branch: c.Branch}, StateDir: state}, nil
}

func (e *Engine) Add(name, prompt string) (int, error) {
	if _, ok := e.Config.Lanes[name]; !ok {
		return 0, fmt.Errorf("unknown lane %q", name)
	}
	if strings.TrimSpace(prompt) == "" || len(prompt) > 65536 {
		return 0, errors.New("prompt must be 1..65536 bytes")
	}
	return e.Store.Add(name, prompt, e.Config.contract(name))
}

func (e *Engine) lock(name string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(e.StateDir, name+".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("%s is busy: %w", name, err)
	}
	return func() { f.Close() }, nil
}

// Run dispatches one wave, with at most one job per free lane. A process
// lock enforces the configured global limit across multiple invocations.
// The database separately enforces lane ownership after crashes.
func (e *Engine) Run(ctx context.Context, report func(string)) error {
	unlock, err := e.lock("scheduler")
	if err != nil {
		return err
	}
	defer unlock()
	if _, err = e.Store.Expire(); err != nil {
		return err
	}
	jobs, err := e.Store.List()
	if err != nil {
		return err
	}
	used := map[string]bool{}
	slots := e.Config.Parallel
	for _, j := range jobs {
		switch j.State {
		case queue.Running, queue.Cancelling:
			slots--
			used[j.Lane] = true
		case queue.Review, queue.Held:
			used[j.Lane] = true
		}
	}
	type completion struct {
		id  int
		err error
	}
	results := make(chan completion, e.Config.Parallel)
	started := 0
	var errs []error
	for _, next := range jobs {
		if started >= slots || ctx.Err() != nil {
			break
		}
		if next.State != queue.Queued || used[next.Lane] {
			continue
		}
		used[next.Lane] = true
		if err := e.admit(next.Lane); err != nil {
			report(fmt.Sprintf("%d %s waiting: %v", next.ID, next.Lane, err))
			continue
		}
		job, err := e.Store.Claim(next.Lane, fmt.Sprintf("pid-%d", os.Getpid()), time.Duration(e.Config.TimeoutSeconds)*time.Second+2*time.Minute)
		if err != nil {
			errs = append(errs, err)
			break
		}
		if job == nil {
			continue
		}
		started++
		report(fmt.Sprintf("%d %s running", job.ID, job.Lane))
		go func(j queue.Job) {
			out := e.execute(ctx, j)
			results <- completion{j.ID, e.Store.Finish(j.ID, j.Token, out)}
		}(*job)
	}
	for n := 0; n < started; n++ {
		r := <-results
		if r.err != nil {
			errs = append(errs, r.err)
			continue
		}
		j, err := e.Store.Get(r.id)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		report(fmt.Sprintf("%d %s %s %s", j.ID, j.Lane, j.State, j.Reason))
		if j.State == queue.Held || j.State == queue.Failed {
			errs = append(errs, fmt.Errorf("job %d %s: %s", j.ID, j.State, j.Reason))
		}
	}
	return errors.Join(errs...)
}

func (e *Engine) current(j queue.Job) error {
	live, err := e.Store.Get(j.ID)
	if err != nil {
		return err
	}
	if live.Token != j.Token || !live.ExpiresAt.After(time.Now()) {
		return errors.New("claim lost")
	}
	if live.State == queue.Cancelling {
		return context.Canceled
	}
	if live.State != queue.Running {
		return errors.New("job no longer running")
	}
	return nil
}

// The watcher bounds silent turns as well as commands that stream output.
func (e *Engine) watch(ctx context.Context, j queue.Job, stop context.CancelCauseFunc) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := e.current(j); err != nil {
				stop(err)
				return
			}
		}
	}
}

func (e *Engine) execute(parent context.Context, j queue.Job) queue.Outcome {
	out := queue.Outcome{State: queue.Held}
	hold := func(err error) queue.Outcome { out.Reason = err.Error(); return out }
	l := e.Config.Lanes[j.Lane]
	if e.Config.contract(j.Lane) != j.Contract {
		return hold(errors.New("lane policy changed since enqueue"))
	}
	dir, base, err := e.Repo.Prepare(j.Lane)
	if err != nil {
		return hold(err)
	}
	out.Base = base
	if err = e.admit(j.Lane); err != nil {
		return hold(err)
	}
	if err = e.current(j); err != nil {
		if errors.Is(err, context.Canceled) {
			out.State = queue.Cancelled
		}
		return hold(err)
	}
	deadline, done := context.WithTimeout(parent, time.Duration(e.Config.TimeoutSeconds)*time.Second)
	defer done()
	ctx, stop := context.WithCancelCause(deadline)
	defer stop(nil)
	go e.watch(ctx, j, stop)
	reply, err := invoke(ctx, j, l, dir)
	out.Result = reply.Output
	if err != nil {
		if !reply.Clean {
			return hold(err)
		}
		if _, dirty := e.Repo.Inspect(j.Lane, base, true, nil); dirty != nil {
			return hold(fmt.Errorf("%w, inspect changes: %v", err, dirty))
		}
		// Cancellation applies to this local process only. A hosted request can
		// still be outstanding, so ambiguous post-submission results stay held.
		if ctx.Err() == nil {
			out.State = queue.Failed
		}
		return hold(err)
	}
	candidate, err := e.Repo.Inspect(j.Lane, base, l.Mode == "read", l.Paths)
	if err != nil {
		return hold(err)
	}
	out.Candidate = candidate
	if err := verify(ctx, l, dir); err != nil {
		return hold(err)
	}
	after, err := e.Repo.Inspect(j.Lane, base, l.Mode == "read", l.Paths)
	if err != nil {
		return hold(err)
	}
	if after != candidate {
		return hold(errors.New("candidate moved during acceptance check"))
	}
	if ctx.Err() != nil {
		return hold(context.Cause(ctx))
	}
	if err := e.current(j); err != nil {
		return hold(err)
	}
	out.State = queue.Succeeded
	if l.Mode == "write" {
		out.State = queue.Review
	}
	return out
}

// Decide serializes rejection and merge. Only a human-supplied full hash
// can approve the candidate, and the check runs again before integration.
func (e *Engine) Decide(ctx context.Context, id int, candidate string) error {
	unlock, err := e.lock("review")
	if err != nil {
		return err
	}
	defer unlock()
	if candidate == "" {
		return e.Store.Reject(id)
	}
	j, err := e.Store.Get(id)
	if err != nil {
		return err
	}
	if j.State != queue.Review || j.Candidate != candidate {
		return errors.New("expected the full commit ID of a pending review")
	}
	l := e.Config.Lanes[j.Lane]
	if l.Mode != "write" || j.Contract != e.Config.contract(j.Lane) {
		return errors.New("review configuration changed")
	}
	before, err := e.Repo.Head()
	if err != nil {
		return err
	}
	if before != j.Base {
		return errors.New("integration branch moved since verification")
	}
	got, err := e.Repo.Inspect(j.Lane, j.Base, false, l.Paths)
	if err != nil {
		return err
	}
	if got != candidate {
		return errors.New("candidate changed since verification")
	}
	checkCtx, cancel := context.WithTimeout(ctx, time.Duration(e.Config.TimeoutSeconds)*time.Second)
	defer cancel()
	if err = verify(checkCtx, l, filepath.Join(e.Repo.Dir, j.Lane)); err != nil {
		return err
	}
	if err = checkCtx.Err(); err != nil {
		return err
	}
	if err = e.Repo.Merge(j.Lane, j.Base, candidate); err != nil {
		return err
	}
	return e.Store.MarkMerged(id, candidate)
}
