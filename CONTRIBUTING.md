# Contributing

Use Go 1.25 or newer, Git 2.31 or newer and a macOS or Linux checkout.
Keep changes focused on one observable behavior. For a bug, include a
regression test that fails before the fix.

```sh
go test ./...
go vet ./...
CGO_ENABLED=0 go build -trimpath -o bin/moof-agents .
./bin/moof-agents demo
```

Run `go test -race ./...` when changing concurrency or process handling.
The race detector may require a C toolchain on the build machine.

Use disposable local repositories with example identities in tests.
Do not include credentials, real transcripts, private paths or vendor data.
An adapter change should include a success case and at least one failed or
cancelled turn. Document any required permissions, data sent off-machine and
limits of the integration in the [CLI guide](docs/cli.md).

Treat worktrees as a way to separate edits. They share repository metadata
and run with local process permissions. Report any unexpected file change or
unverified merge as a correctness issue.
