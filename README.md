# Schematicx

Schematicx runs software factories: GitHub issues go through stations (triage, build, review, merge), where AI agents
do the work and people stay in charge. It is one Go binary with an embedded web client and SQLite: no database server.

## Requirements

Building from source needs Go at the version [go.mod](go.mod) names (1.27 now) and Node with npm for the web client in
[web/](web/package.json). The built binary needs neither.

## Quick start

The Makefile has no build target. Build the web client first, since the binary embeds `web/dist`, then the binary:

```sh
cd web && npm ci && npm run build && cd ..
go build ./cmd/schematicx
```

Create a home (default `$SCHEMATICX_HOME`, then `~/.schematicx`) and start it:

```sh
./schematicx init --example minimal --github <owner/repo>
./schematicx start
```

`init` asks on stdin for each value no flag gave (pass `--yes` to skip the questions) and prints an access token once.
`start` prints the address it serves; open it in a browser. `./schematicx` with no command prints the full help.

## Definitions

A definition is a folder of plain files describing the factories, their stations and where work goes next; the format
is in [docs/definition.md](docs/definition.md). Two examples ship with the binary, and
`schematicx init --example <name>` copies one into the home: [examples/minimal](examples/minimal) and
[examples/full](examples/full). `schematicx check [<folder>]` reads a definition folder, or every folder under `examples/`, and prints the next three runs of each schedule.

## Agents and accounts

Schematicx starts the `claude` CLI for its agents, and `codex` for stations with `provider: codex`, and lets each use
its own login; it never reads or stores those credentials. One person running it on their own subscription is fine. A
factory that serves a team needs a Claude Console API key, or workload identity federation, for the agents, not a
personal login.

## Docs

- [docs/definition.md](docs/definition.md): the definition format, its stations, tools and outcomes.
- [docs/engine.md](docs/engine.md): how the engine takes a work item through its factory.
- [docs/web-api.md](docs/web-api.md): what the client reads to show a work item and its agents.

## Licence

MIT; see [LICENSE](LICENSE).
