# Review a change with Git alone

[Back to the project](../README.md) · [Worktrees and routing](worktrees-and-routing.md)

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
