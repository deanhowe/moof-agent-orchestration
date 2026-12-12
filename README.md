# Moof Agent Orchestration

**Give each coding agent a worktree. Give each issue one owner. Merge only the commit you checked.**

Claude, Codex, Cursor, Copilot and Kiro can work on the same repository without
sharing an editor, a branch or a conversation. A local coordinator routes issues,
checks capacity and keeps the evidence for each decision. The proposed
[Grok lane](docs/grok-lane.md) adds triage, planning and a second read of a patch.

This is a **design guide**. You can try the Git workflow by hand, then automate
one step at a time with your own issue tracker and agent tools. The queue,
credentials, working copies and merge decision stay under your control.
A hosted model still receives the context you send it.

```mermaid
flowchart TD
    I["Issue with scope and acceptance checks"] --> R["Local router chooses a lane"]
    R --> A{"Capacity, permissions and ownership verified?"}
    A -->|No| H["Hold and record the reason"]
    H -->|Fresh evidence| R
    A -->|Yes| W["One agent in its own Git worktree"]
    W --> C["Local commit or read-only findings"]
    C --> V{"Lead checks the exact result"}
    V -->|Needs work| I
    V -->|Approved commit| M["Merge locally into main"]
    V -->|Accepted findings| F["Attach findings to the issue"]
```

A **lane** pairs a harness (the program that runs an agent) with a job and a
set of permissions. A reviewer can read a candidate while another agent writes
on a different branch. Only the lead updates the integration checkout.

## Quick start — review a change locally

Try an issue small enough to check by eye. **Change the retry default from two
to three. Only `retries.txt` may change.** You play the coordinator, a Codex
writer and a Claude reviewer. The exercise needs no model account, network
connection or agent software.

Run this block in a POSIX shell with Git 2.28 or newer, `mktemp` and `cmp`.
It creates a disposable repository, gives it a local demo identity and prints
its location. The three directories share one Git history.

```sh
(
  set -eu
  lab=$(mktemp -d "${TMPDIR:-/tmp}/agent-demo.XXXXXXXX")
  cd "$lab"
  printf 'Demo directory is %s\n' "$PWD"
  git init -q -b main lead
  cd lead
  git config --local user.name 'Demo Lead'
  git config --local user.email 'lead@example.invalid'
  printf '2\n' > retries.txt
  git add -- retries.txt
  git commit -qm 'Set the initial retry default'
  git worktree add -b agents/codex ../codex main
  git worktree add -b agents/claude ../claude main

  # The writer changes only its own checkout.
  printf '3\n' > ../codex/retries.txt
  git -C ../codex add -- retries.txt
  git -C ../codex commit -qm 'Allow three retries'
  candidate=$(git -C ../codex rev-parse HEAD)

  # The lead prepares the idle reviewer's checkout at that exact commit.
  git -C ../claude merge --ff-only "$candidate"
  git diff main "$candidate"
  git diff --check main "$candidate"
  test "$(git diff --name-only main "$candidate")" = retries.txt
  printf '3\n' | cmp - ../claude/retries.txt
  printf '2\n' | cmp - retries.txt

  printf 'Type yes to merge the reviewed commit locally > '
  read -r answer
  if [ "$answer" = yes ]; then
    git merge --ff-only "$candidate"
  fi
  git worktree list
  cat retries.txt
)
```

The diff should show one line changing from `2` to `3`. Before approval, the
reviewer sees `3` while the lead still sees `2`. Type `yes` and the last line
will be `3`. Press Enter to keep `main` at `2`. A failed check stops the block
before the merge.

## Put it to work

| When you need to… | Start here |
| --- | --- |
| Assign an issue, keep agents separate and recover a lost session | [Worktrees and routing](docs/worktrees-and-routing.md) |
| Decide when to start, what to grant and which result to merge | [Admission and guards](docs/admission-and-guards.md) |
| Add a read-only adviser and control what crosses the cloud boundary | [Grok lane design](docs/grok-lane.md) |

For a first live run, give one agent a read-only question with a known answer.
Check its tool use, working directory and result before giving a writer its
first issue. The demo above exercises Git isolation only.

## License

[MIT](LICENSE) © 2026 Dean Howe.
