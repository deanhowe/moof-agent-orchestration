# Moof Agent Orchestration

**One Git worktree per agent. One owner per job. Merge only the commit you reviewed.**

`moof-agents` is a local scheduler for coding tools. It runs commands in
parallel, keeps a durable SQLite queue, checks the changes each worker made
and waits for your approval before updating the integration branch.

The Go executable embeds SQLite. You supply Git and the tools you want to run.
There is no server to provision and the demo needs no credentials.

## Run it in a minute

Build from this directory with Go 1.25 or newer and Git 2.31 or newer on
macOS or Linux. A first build needs the Go modules listed in
[go.mod](go.mod) in your module cache or available to your Go toolchain.

```sh
CGO_ENABLED=0 go build -trimpath -o bin/moof-agents .
./bin/moof-agents demo
```

The demo creates a disposable repository and starts two deterministic local
commands. A reader sees a retry limit of `2`. A writer changes it to `3` and
commits in a second worktree. The scheduler checks the permitted path and
file contents. The demo verifies that `main` still has `2`, approves that exact
commit and checks the final value before removing its own temporary files.

In your own project, **only the explicit `merge` command approves a change**.
The scheduler never pushes. See the [CLI guide](docs/cli.md) to connect a
command, run a queue and review a candidate.

## How a job moves

```mermaid
flowchart TD
    Q["Local issue queue in SQLite"] --> S["Scheduler picks a free lane"]
    S --> A{"Capacity and permissions available?"}
    A -->|No| W["Wait for fresh evidence"]
    W --> S
    A -->|Yes| C["Claim job and prepare its Git worktree"]
    C --> D["Dispatcher launches a command adapter"]
    D --> V{"Check process, changes and tests"}
    V -->|Read result| R["Record findings"]
    V -->|Uncertain| H["Hold for inspection"]
    V -->|Writer passed| P["Lead reviews the commit"]
    P -->|Exact ID approved| M["Recheck and fast-forward locally"]
```

## Bring your own harness

A lane binds a name, executable, permissions and checks. Two adapters are
included. `stdio` sends a plain prompt to a command. `json` sends a structured
request and validates the job ID in the reply. You can connect a compatible
CLI or a bridge for Claude, Codex, Cursor, Copilot, Kiro or Grok. The project
does not ship vendor SDKs, credentials or six tested provider integrations.
The [Grok lane](docs/grok-lane.md) is a design for triage and review.

**Use trusted commands and repositories.** A Git worktree separates working
files. It does not stop a process reading other directories, using the network
or changing shared Git references. Read mode checks the resulting Git state.
For untrusted code, enforce isolation outside this program. A hosted provider
can receive data from its own client.

## Read the design

| Topic | What it covers |
| --- | --- |
| [CLI and adapter contract](docs/cli.md) | Configuration, queue operations, checks and recovery |
| [Git walkthrough](docs/git-walkthrough.md) | Try the same review pattern by hand, without building Go |
| [Worktrees and routing](docs/worktrees-and-routing.md) | Ownership, leases and session recovery |
| [Admission and guards](docs/admission-and-guards.md) | Load, credentials, capacity and the wider design |
| [Grok lane](docs/grok-lane.md) | Proposed cloud handoff and local verification |

## Development

```sh
go test ./...
go vet ./...
```

Tests run in temporary repositories using local commands. They do not need
provider accounts. Keep credentials and personal details out of fixtures.
See [contributing](CONTRIBUTING.md) for the checks expected with a change.

## License

[MIT](LICENSE)
