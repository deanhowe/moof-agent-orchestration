# Admission and guards

[Overview and quick start](../README.md) · [Worktrees and routing](worktrees-and-routing.md) · [Grok lane](grok-lane.md)

This chapter describes the wider design. The [CLI reference](cli.md) lists
the controls implemented in this build. The executable checks available
memory, optional allowance receipts, worktree state and local command results.
It does not probe a provider’s model identity or enforce a network sandbox.

An idle lane can still be the wrong place to send work. Its allowance may have
expired, its tools may be unavailable, or the last worker may still own its
directory. **Admission** is the decision to start a particular attempt using
evidence collected for that attempt.

## Observe without starting work

Keep three operations separate. A collector samples the machine and provider.
A status view reads those samples without prompting a model, opening a session
or refreshing a quota. A policy function takes the observations and a time,
then returns a decision without changing the queue.

| Observation | What the coordinator still needs to establish |
| --- | --- |
| An executable is installed | The adapter can select the required model and enforce the requested permissions. |
| A tool is listed in configuration | The assigned session can call the required tool. Use a harmless capability check. |
| A controller is running | The worker is live and has a free slot. Stored conversations are historical records. |
| The queue says `active` | A specific worker holds the current claim and worktree lease. |
| A quota sample shows 40% left | The source, units, scope and timestamps are valid for this lane and its required allowance. |

An offline view should report `unknown` for live facts it could not probe.
Never convert a failed queue read to zero jobs or a missing usage sample to
unlimited capacity. Keep each lane's probe failures separate.

## Protect the machine

These example settings are a starting point. Sample before dispatch and keep
a short history so you can tell a transient spike from sustained pressure.

| Signal | Example policy |
| --- | --- |
| Free memory | Below 20%, hold new work. Let active turns finish. |
| Swap use | When the free-memory reading is unavailable, hold at 80% swap use or above. If neither reading works, hold until capacity is known. |
| Load per CPU or GPU use | Apply only when a limit is configured. An enabled limit needs a current reading. |
| Idle agent CPU | If a managed harness has no active turn and sustains 300% CPU for 180 seconds, close that harness and restart it on demand. Here 100% means one core. |

Track which processes the coordinator started. A machine-wide load reading can
justify pausing dispatch. It cannot identify a process that is safe to stop.
Keep a busy worker, an idle controller and an unrelated user process distinct.

## Check twice before sending a prompt

**Before claiming**, validate the issue, allowed paths, base commit, worker
identity, free worktree, execution limits, machine capacity and any required
allowance. Check that the chosen adapter can enforce the job's tool and network
policy. A failed requirement leaves the issue waiting.

**Immediately before starting**, collect fresh observations. Require the
current claim token, unexpired lease, same assignment, correct checkout and
effective session permissions. Recheck capacity, selected model and required
tools. If any check fails, record the reasons and withhold the prompt. Resolve
ownership before freeing the slot.

For a lane with a five-minute maximum sample age, evaluate the timestamps
directly. Use a common clock and seconds for all three times.

```text
fresh = observed_at <= now < expires_at
        and now - observed_at <= 300
allowance_ok = fresh and remaining_percent >= required_percent
```

For example, a reading taken at 10:00 and expiring at 10:05 can admit a claim
at 10:04. If setup finishes at 10:05, hold launch and collect a new reading.
A fresh reading alone reserves no budget. Coordinate reservations separately
when several workers share an allowance.

Return a stable primary reason plus every blocker so the operator can fix them
together. For example, a scheduler might receive this decision.

```json
{
  "allowed": false,
  "reason_code": "allowance_expired",
  "blockers": ["allowance_expired", "worktree_busy"]
}
```

Give the runner explicit limits for elapsed time, turns and tool calls.
A prompt asking for zero tool calls cannot prevent one. Observing a tool
after it starts can invalidate a result, but preventing access requires
permissions enforced before execution. Distinguish
the requested model, the selected model and the model reported in the reply.
When the last identity is required, hold any result that lacks it.

## Keep credentials out of the worktree

- Store values in the operating system keychain or an equivalent local secret
  manager. Configuration contains a reference, the permitted lane and the
  purpose of the grant.
- Give a job only the credentials it needs. Prefer a local adapter that makes
  the authenticated call itself. If a process needs a value, inject it into
  that process's environment at launch. Prevent inheritance by unrelated child
  processes and redact errors.
- Keep secrets out of issues, prompts, transcripts, command lines, diffs and
  logs. Record the grant name and outcome only. Do not give an agent a push
  credential to make a local commit.
- Never commit `.env` or `.env*` files. Ignore them locally and check the staged
  paths and contents before committing. An ignore rule does not protect a file
  already tracked by Git. If a value escapes, stop the handoff and rotate it.

## Verify before merge

A provider can finish a turn successfully and still return a bad patch.
Require independent evidence for each step.

1. **Match the attempt.** Accept a result only under its original, current
   claim and unexpired lease. Check the terminal turn state, account for owned
   child processes and inspect side effects. A persistent controller may stay
   up between turns. Unexplained writes or children keep the result on hold.
2. **Pin the candidate.** Record the base and candidate commit IDs. Review
   `git diff --name-status "$base" "$candidate"`, the full diff and
   `git diff --check "$base" "$candidate"`. Inspect the writer's status for
   uncommitted or untracked work. Check scope and secrets independently.
3. **Test the proposed tree.** In a clean checkout at the candidate, run the
   issue's acceptance checks and the project's tests. Record commands, outcomes
   and the tested commit. A read-only assignment also needs evidence that the
   source stayed unchanged. Have an independent reviewer examine the result.
4. **Merge what passed.** With the lead checkout clean and `main` still at the
   verified base, the lead can run `git merge --ff-only "$candidate"`. If
   `main` moved, prepare and verify a new integration candidate against it.
   Record the actual merged ID on the issue.

## Handle cancellation and late results

A cancellation request applies to one attempt. Before submission, verify that
no prompt went out and that cleanup completed. After submission, wait for the
matching terminal cancellation, owned process cleanup and a check for side
effects. Keep partial output separate from accepted results.

If completion races cancellation, a worker crashes without terminal evidence
or an old token returns after reassignment, hold that attempt for inspection.
Do not let it complete a successor's issue or trigger an automatic retry.
