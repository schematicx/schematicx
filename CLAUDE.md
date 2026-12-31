# Schematicx

Conventions for this repo. Agents and people follow them in every change.

**Check command:** `make check`. It runs three targets, each of which also works alone from a clean checkout and does its own setup (the client's `npm ci` and build into `web/dist`, which `web/embed.go` embeds; `web/pixel-diff`'s `npm ci` and `node warm.mjs`). `make check-go` runs `scripts/no-local-paths.sh` (before the client build), `golangci-lint fmt --diff`, `golangci-lint run`, `sqlc diff`, the Go tests and `schematicx check` on the examples. On a person's or agent's machine it runs `go test -race ./...`, where Go skips packages whose code, dependencies and files their tests read didn't change since their last pass (`internal/ticket` and `internal/gateway` can run again after changes outside their imports, since their boundary tests read the Go source under `internal/` and `cmd/`); in CI (`CI` set) it runs `go test -race -shuffle=on ./...`, which runs every package in shuffled order. `go clean -testcache` makes the next run run everything again. `make check-web` runs `web/`'s types, vitest and oxlint, `web/pixel-diff`'s tests and cache check (`check-web-unit`), then `web/e2e` (`check-web-e2e`). `make check-design` runs the accessibility check (`web/pixel-diff/check-a11y.mjs`, which runs axe on every state in dark and light and fails on a serious or critical violation), and then the demo file check (`web/pixel-diff/check-demo-file.mjs`, which builds `web/fixtures.html` into one file in `web/dist-demo/` with `npm run build:demo` and fails when a state, in dark or light, cannot be reached from `file://`, from its link on the page's list of states, without a page error or a request for anything but the file itself or `data:`, or does not show its `expect` test id after its steps). `make check` runs every step once, in the order check-go, check-web-unit, check-design, check-web-e2e, and stops at the first failure; CI runs the three targets as parallel jobs, gated by a `check` job. The accessibility check and the demo file check run their states on several pages at once, one per core by default, or `--workers <n>`; their results keep one worker's order. So issues no longer need a separate "Done when" line for any of them. The accessibility check and the demo file check need `web/node_modules`, `web/pixel-diff/node_modules`, and the same Chromium for playwright-core, installed with `cd web/pixel-diff && npx playwright-core install --with-deps chromium` (as `.github/workflows/ci.yml` does) or found through `PLAYWRIGHT_BROWSERS_PATH`. When one cannot run, it is a failure, not a skip. `PIXEL_DIFF_ALLOW_SKIP=1` lets them skip loudly instead; it is for a person's own machine only, never CI or the factory. `web/e2e` (after the client build, which the binary embeds) opens every page against the real binary with @playwright/test, under a 60 s limit that does not count the build, on the same Chromium and with the same `PIXEL_DIFF_ALLOW_SKIP` rule; `web/e2e/README.md` has its rules. A change is done when `make check` passes.

**Design:** the client's demo page is the design: `web/fixtures.html`, the App over a fake server, built into one file in `web/dist-demo/` with `cd web && npm run build:demo`. A new screen is designed there, with the client's own components and made-up data, before the engine serves it. Its states are described in `web/pixel-diff/states/app.mjs`, each as a scene and the steps that reach it; [`web/DESIGN.md`](web/DESIGN.md) says how to design on it, and `web/pixel-diff/README.md` says more about the checks.

**No local details:** never write absolute paths from a machine (`/Users/<name>/…`, `/home/<name>/…`, `C:\Users\<name>\…`), user names or e-mail addresses into the repo. Use paths relative to the repo, or placeholders like `<repo>`. `scripts/no-local-paths.sh` fails the check on such paths and on e-mail addresses, other than placeholders at `example.com`/`.org`/`.net` or `<name>@<domain>`.

**Go version:** `go 1.27` in `go.mod`, with `toolchain go1.27.5`. Move to each new Go release within a month of it.

**Layout:**

```
cmd/schematicx/        main: flags, wiring, start
internal/workitem/     finding new work items, scheduling them and setting their ticket state; the types are in internal/factory
internal/engine/       carrying out agent runs, turns and their end state; the run and entry types are in internal/factory
internal/runner/       the working folders of agent runs (worktrees, temporary folders, ending what is left in them) and starting the agents' programs in them; knows no station, database or GitHub
internal/agentcli/     the agents' programs' (claude, codex) arguments and output, used by internal/runner to start them
internal/worktree/     git worktrees and branches of a clone
internal/process/      process groups killed whole, and killing every process working in a folder
internal/factory/      what a factory, a station, a work item and a run are, and a work item's branch names; imports nothing from this repo
internal/commandoutput/ the first line of a command's output or error, for messages
internal/gitremote/    git calls that reach origin (push, fetch, origin's default branch and branches); the gateway's git side
internal/gateway/      the gateway's bare copies of the repos, what runners may fetch from and hand in to them over git's HTTP protocol, and the pushes to GitHub
internal/gatewayjobs/  the engine's calls to the gateway as jobs the gateway takes from the engine's server: the board, its protocol and the gateway's taker; knows no engine, gateway or GitHub
internal/github/       GitHub's HTTP API: pull requests, checks, issues, logins
internal/gateway/      the gateway's API: fixed actions on GitHub behind a key made at start, taken as jobs from the engine's board, a client with *github.Client's methods that puts its calls on that board, errors kept across the line
internal/definition/   reading the factory definition
internal/sqlite/       SQLite: open, migrate, the SQL migrations and queries, the Go sqlc generates, transactions
internal/httpapi/      HTTP handlers and the event stream; no business rules
web/                   the React client, built into the binary with `embed`
```

**Engine, runner and gateway:** the code is split along three future programs, and a new feature belongs to one of them.

- The engine (`internal/engine`, `internal/workitem`) decides what happens next. It reaches the others only through interfaces: `engine.Remote` and `engine.Pulls` for origin and GitHub, and for folders, turns and the git work between them only through turn and action jobs that runners take (`runner.Jobs`).
- The runner (`internal/runner`, `internal/worktree`, `internal/process`, `internal/agentcli`) starts agents and does git work in their folders, on any machine. It knows no station, database or GitHub.
- The gateway (`internal/gitremote`, `internal/github`, `internal/gateway`) holds the keys: it is the only place git or HTTP reaches GitHub. `internal/gateway` is the only place that reads GitHub tokens, the main one and each identity's; the engine reaches GitHub through its client and names an identity (`gateway.Client.As`), never sending a token. The client puts each call as a job on the engine's board (`internal/gatewayjobs`), which the gateway takes (`Server.Pull`); the gateway's listener serves its copies of the repos, which runners fetch from and hand commits in to, and refuses anything under `/gateway/v1/`. As a program of its own (`schematicx gateway start`, beside `schematicx engine start`) it also passes `/runner/v1/` and `/mcp/` on to the engine unchanged, so runners reach only the gateway and the engine holds no GitHub key. A forbidigo rule in `.golangci.yml` fails on a token source or `github.Client` in any other non-test file.

`.golangci.yml`'s depguard rules enforce the line; a change that needs to cross it adds to an interface, not an import.

Packages are named after what they're about, not after a layer: no `utils`, `common`, `models` or `services`. Business rules live in the domain packages; `httpapi` and `sqlite` translate.

**HTTP:** the standard library's `net/http` with `ServeMux` patterns (`GET /api/workitems/{id}`). No router or web framework. JSON with `encoding/json`. The event stream is server-sent events.

**SQLite:** `modernc.org/sqlite` (pure Go, so the binary needs no C compiler). One database file. On open: `journal_mode=WAL`, `busy_timeout=5000`, `foreign_keys=ON`, `synchronous=NORMAL`. Two pools: a writer with `SetMaxOpenConns(1)`, and a reader pool. Every write goes through the writer, so writes never wait on each other with `database is locked`.

**Migrations:** numbered SQL files in `internal/sqlite/migrations/` (`0001_init.sql`, …), embedded in the binary and applied in order at startup; the applied number is kept in `schema_migrations`. Forward only: a released migration is never edited, a mistake is fixed by the next one. Going back to an older version means restoring the database backup made before the update: an older version refuses to open a database with a migration it doesn't know, so a change needs no code to let an older version read newer data.

**SQL:** queries are written as SQL in `internal/sqlite/queries/*.sql`, and sqlc generates the Go code for them. Generated files are committed and never edited by hand; `sqlc diff` in the check catches stale ones. Timestamps are stored as UTC RFC 3339 text, JSON as text with SQLite's JSON functions.

**Errors and logging:** wrap errors with context, `fmt.Errorf("start run %d: %w", id, err)`, and check them with `errors.Is` and `errors.As`. Log with `log/slog`, structured, one logger passed in from `main`. No `panic` outside `main` and impossible states.

**Tests:**
- The standard `testing` package, with `github.com/google/go-cmp` for comparing values. No assertion library.
- Each test is Given / When / Then, written as three comment lines, and named after the behaviour: `TestStartRun_RefusesWhenTheStationIsBusy`.
- Tests that touch the database use a real SQLite file in `t.TempDir()`, migrated by the real migrations. No mocked database. They get it from `internal/sqlite/sqlitetest` (`Path` or `Open`): a copy of one file migrated once per test program. `internal/sqlite`'s own tests use its in-package `openMigrated`. Only tests about opening or migrating a database run the migrations themselves.
- HTTP handlers are tested through `httptest` against the real router.
- `claude -p` is replaced in tests by a script that prints a recorded result, set through `runner.Work.ClaudeCommand` (the `Work` of the local runner the tests run), which the binary leaves empty to find `claude` on `PATH`.
- Table tests where cases share one shape; separate tests where they don't.

**Linting:** golangci-lint v2 with `.golangci.yml`: the default linters (errcheck, govet, ineffassign, staticcheck, unused) plus `errorlint`, `bodyclose`, `noctx`, `sqlclosecheck`, `rowserrcheck`, `nilerr`, `misspell`, `revive` (exported names documented). Formatting with `gofumpt` and `goimports` through `golangci-lint fmt`. No `//nolint` without a reason after it.

**Dependencies:** few. A new module needs a line in its PR saying why the standard library won't do. A PR may not add a dependency version published less than 7 days ago; an exception goes in `dependency-cooldown-exceptions.txt` with a reason.

**Code owners:** changes to `.github/`, `.factory/`, `.coderabbit.yaml` and `dependency-cooldown-exceptions.txt` need the owner's approval, as set in `.github/CODEOWNERS`.

**Comments:** only what the code can't say: why, constraints, links to the Kotlin behaviour being recreated. No comments that narrate the code.
