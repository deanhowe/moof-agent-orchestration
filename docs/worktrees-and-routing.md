# Worktrees and routing

[Overview and quick start](../README.md) · [Admission and guards](admission-and-guards.md) · [Grok lane](grok-lane.md)

The scheduler can stay running between jobs. It launches a fresh command for
each assignment. A harness that supports ongoing conversations can resume a
session in its own bridge. The coordinator does not assume session continuity.

Keep the brief and the latest verified result on the issue. If a session
disappears, another worker can pick up from that record. Start a fresh
conversation when the next job has different data permissions.

With the [Go CLI](cli.md), the coordinator creates and manages lane directories
inside Git’s private metadata directory. The manual examples below use sibling
directories to show the underlying Git operations. Use them in a different
checkout from the automated lanes to avoid competing for branch names.

## Give every writer a place to work

Start in the lead's checkout of a repository with a committed `main` branch.
For a new pair of lanes, choose unused sibling directories and branch names.
The lead runs these commands once.

```sh
git status --short --branch
git worktree list
git worktree add -b agents/cursor ../project-cursor main
git worktree add -b agents/kiro ../project-kiro main
git worktree list
```

Each worktree has its own files, index and current branch. Commits and branch
references are shared. A commit from Cursor is immediately available for Kiro
to inspect by ID. Neither agent needs to push or copy a patch.

| Checkout | Branch | Who can change it |
| --- | --- | --- |
| Original | `main` | Lead, after verification |
| `../project-cursor` | `agents/cursor` | Cursor while assigned |
| `../project-kiro` | `agents/kiro` | Lead prepares the review snapshot, Kiro reads it |

Use the same pattern for each additional agent. Two instances of the same
harness need distinct directories, branches and worker identities. Give each
writer its own build output, test database and port if those resources would
otherwise be shared.

**A worktree separates edits.** It does not confine a shell or protect shared
Git references. Restrict the agent's working directory, tools and write access
independently. If setup fails, hold the issue. Never silently redirect a writer
to the lead's checkout.

## Turn an issue into an assignment

This YAML card is for a human dispatcher. The CLI uses its own JSON configuration and local queue. Here is the
[manual retry example](git-walkthrough.md) with Cursor writing and Kiro reviewing.

```yaml
issue: retry-default
goal: Change the retry default from two to three
base: main
writer: cursor
reviewer: kiro
allowed_paths:
  - retries.txt
acceptance:
  - The only changed path is retries.txt
  - Its complete contents are the digit 3 followed by one newline
  - The project test suite passes
```

Before dispatch, resolve `main` to a commit ID. Record the repository, that
base ID, the lane, its resolved directory and branch, permissions, time limit
and checks. Freeze this assignment once claimed. A wider scope needs a new
assignment and another admission decision.

1. **Route by job.** Filter lanes by required tools, permissions and data
   policy. Pick an available one. A harness preference breaks ties only among
   eligible lanes. A reviewer gets a separate read-only assignment.
2. **Reserve the work.** Apply the [admission checks](admission-and-guards.md).
   In one transaction, claim the issue and reserve the worktree for a worker
   until a deadline. Issue a unique attempt token. If two dispatchers race,
   only one may succeed. With a manual queue, designate one dispatcher.
3. **Start in the right place.** Immediately before launch, recheck the claim,
   lease, directory, branch, base commit and capacity. Give the agent only the
   issue and the tools for its job. Let it test and commit on its own branch.
4. **Hand off an immutable result.** Record the candidate ID, changed paths,
   check results and any unresolved questions against the current attempt.
   The coordinator validates ownership before it accepts the handoff. The
   reviewer reads the recorded commit even if the writer's branch moves.
5. **Integrate once.** The lead checks the diff and repeats the acceptance
   checks on the proposed result. Record the integrated commit or return the
   issue with the failing check. Release the worktree only after accounting for
   running processes and all edits.

Two worktrees can still change the same line. While Cursor edits `retries.txt`,
Codex can work on an unrelated parser. A second request to tune the retry
default waits until the first lands. If a dependency changes during review,
verify the combined result again.

## Reuse a lane without mixing issues

While the agent is idle, inspect its checkout from the lead directory.

```sh
git -C ../project-cursor status --short --branch
git -C ../project-cursor log --oneline main..HEAD
git -C ../project-cursor rev-parse --show-toplevel
```

Check that the directory and branch match the lane. If the checkout is clean,
all its commits are integrated and the lease is free, the lead can advance it
with `git -C ../project-cursor merge --ff-only main`. Confirm its `HEAD` equals
the intended base before assigning work. Preserve any untracked files,
unmerged commits or diverged history and resolve ownership first.

## Recover without guessing

| Observation | Next action |
| --- | --- |
| The controller restarted | Check whether the same conversation resumed. If its identity changed or cannot be checked, mark context lost and rebuild the brief from the issue. |
| A worker stopped reporting | Hold its checkout. Inspect the owned processes, diff and commits before reassigning the issue. An expired lease alone cannot stop a process. |
| A previous attempt replies late | Retain its evidence separately. Only the current token and an unexpired lease can finalize a result. |
| The review fails | Return a specific failing check to the writer. Give the revised commit a fresh review. |

Keep a read-only status view with the lane, current issue, session state,
claim age, last check and hold reason. Keep private session identifiers out of
that view. Reading status should never start an agent or spend a model turn.
