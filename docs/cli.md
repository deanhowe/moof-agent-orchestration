# Run a local queue

[Overview](../README.md) · [Worktrees](worktrees-and-routing.md) · [Admission](admission-and-guards.md)

## Try a read job

Build the executable as shown in the README and put it on your path. Run
these commands from the root of a trusted, committed Git repository on
`main`. Use `moof-agents init trunk` if your branch is named `trunk`.

```sh
moof-agents init
moof-agents add history "Show the latest commit"
moof-agents run
moof-agents status
moof-agents show 1
```

`init` refuses to overwrite existing configuration. The starter lane runs
`git log -1`, so its answer is always the most recent commit regardless of
prompt. This proves the queue, checkout and handoff without sending any
information to a provider. Use the ID returned by `add` for subsequent jobs.

`run` dispatches one wave of eligible jobs. `serve` repeats waves with a
two-second pause until interrupted. Each wave waits for its workers to finish.
Jobs on a lane run in arrival order. A busy, held or pending-review lane
leaves other lanes free to run. An unmet admission condition leaves the job
queued and prints the reason. A failed or held job makes `run` exit nonzero.

## Private state

The main checkout owns `.git/moof-agents/`. Run the CLI from that checkout,
not a linked worktree. This implementation uses a normal local Git directory.

| Path under that directory | Purpose |
| --- | --- |
| `config.json` | Trusted operator configuration, read again between waves |
| `queue.db` | Embedded SQLite database with prompts, replies, claims and events |
| `trees/<lane>` | Working copy on `agents/<lane>` |
| `<lane>.budget.json` | Optional allowance reading supplied by an operator or collector |

The database and configuration are local plaintext. Restrict access to the
checkout. Keep secrets out of prompts, arguments and output. `status` lists
states and candidate IDs without showing prompt or reply text. `show` includes
both, so inspect it privately. To avoid storing prompt text in shell history,
pipe it into `moof-agents add LANE -`. Input is limited to 64 KiB.

## Configure a lane

Replace the starter configuration with the following example only after
installing your own compatible commands. The executable names are placeholders.
Lane names are lowercase letters, digits, hyphens and underscores, starting
with a letter. Choose a different name for each concurrent worker.

```json
{
  "branch": "main",
  "parallel": 2,
  "timeout_seconds": 120,
  "min_free_percent": 20,
  "lanes": {
    "reviewer": {
      "mode": "read",
      "adapter": "json",
      "command": ["my-review-bridge"]
    },
    "writer": {
      "mode": "write",
      "adapter": "stdio",
      "command": ["my-coding-tool"],
      "paths": ["retries.txt"],
      "check": ["my-retry-test"]
    }
  }
}
```

The program executes argument arrays directly. Use an absolute executable path
or a program on `PATH`. The current directory is the assigned worktree. Provide
an explicit command that can run without an interactive prompt. Tell writers
to make a local commit and leave the worktree clean. `paths` contains exact
repository-relative filenames. A writer needs both `paths` and `check`.
The check must exit zero for success and should exercise the intended behavior.

The lane configuration, integration branch, timeout and memory threshold are
bound to the job when it is queued. If those settings change, the scheduler
holds the old assignment when it attempts to run. A missing tool or required
variable can also keep it waiting. Requeue under the new policy as a new job.

## Adapter contract

The dispatcher invokes a new process for each job. The process owns any
persistent model session. Its exit status must be zero and it must produce
nonempty output. Combined standard output and error are capped at 32 KiB.
A truncated agent reply fails validation. Use stderr sparingly, especially
with the JSON adapter where the entire combined stream must be one JSON value.

- **stdio** receives the prompt on stdin followed by a newline and returns text.
- **json** receives one object on stdin. The optional `paths` field lists
  permitted files. Return one object with the same numeric ID and a nonempty
  `result` string. Unexpected fields or a mismatched ID reject the reply.

A local review bridge could receive this request.

```json
{"id":7,"mode":"read","prompt":"Check the retry count."}
```

A valid response could look like this.

```json
{"id":7,"result":"The loop makes three calls, including the initial attempt."}
```

Neither the job ID nor the reply grants approval to merge. Avoid executing
model output. Apply any cloud disclosure rules in your bridge before forwarding
text. The coordinator does not verify provider identities or police the network.

## Admission and secrets

The scheduler checks executables, required variables, memory and any configured
budget before claiming and immediately before launch. `parallel` accepts 1–32,
and `timeout_seconds` accepts 1–86400 for a turn and its check together.
The claim includes two extra minutes for Git setup and cleanup. The scheduler
checks for expired claims before each wave.

Available memory uses Linux `MemAvailable` or an estimate from free, inactive
and speculative pages on macOS. A zero threshold disables that gate.
An optional lane field `minimum_remaining_percent` enables a budget floor.
Provide a receipt with integer Unix seconds and a percentage, for example
`{"observed_at":1800000000,"expires_at":1800000300,"remaining_percent":75}`.
Use current timestamps. Missing, future, expired or older-than-five-minute
samples block work. A receipt is a local observation. It reserves no capacity.

Prefer a bridge that obtains credentials through the OS keychain. If required,
`"env": ["PROVIDER_TOKEN"]` explicitly forwards a variable by name to that
command. Values must already be present in the launching environment.
Lane grants are excluded from the separate check. Standard process settings
such as `HOME` and `PATH` remain available. Exact-value redaction is best effort
and cannot protect transformed secrets or files a tool writes itself.
Keep `.env*` files outside Git.

## Review, approve or recover

For a job in `review`, inspect the full commit range shown by `show`. Substitute
the actual IDs for the shell variables below. Review every intermediate commit,
including its author and message.

```sh
git log --format=fuller -p "$base..$candidate"
git diff --check "$base" "$candidate"
moof-agents merge "$id" "$candidate"
```

The lead supplies the full approved hash. The program reruns the check and
refuses integration if the base or candidate moved. Only a fast-forward is
allowed. It never resolves conflicts, rewrites branches or pushes.

| Situation | Action |
| --- | --- |
| Queued work is no longer needed | `moof-agents cancel ID` cancels it immediately. |
| A job is running | `cancel ID` requests cancellation. The dispatcher stops its local process group. A hosted request may still be active. |
| A completed write needs revision | `reject ID` moves it from `review` to `held` and preserves the branch. |
| A lease expired, work changed unexpectedly or cancellation was ambiguous | Inspect the process state, worktree, commits and any external effects. The lane remains on hold. |
| Reconciliation is complete | `resolve ID fail` closes the held job. `resolve ID retry` queues the same assignment again with a fresh claim on the next run. |

Resolution never discards edits. If the lane contains unmerged work, preserve
it and reconcile its branch before reuse. Use a new lane for independent work.
If a process stops between a Git merge and its queue update, inspect the actual
lead commit before deciding how to reconcile the record.
