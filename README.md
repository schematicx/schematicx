# Schematicx

Schematicx runs software factories: GitHub issues go through stations (triage, build, review, merge), where AI agents
do the work and people stay in charge. It is one Go binary with an embedded web client and SQLite: no database server.

## Quick start

You need:

- macOS or Linux, on arm64 or amd64.
- [Claude Code](docs/providers/claude.md), installed and signed in.
- A clone of the GitHub repo the factory works on.
- A GitHub key for that repo in `GITHUB_TOKEN`, such as a classic token with the `repo` scope.

Install the latest release:

```sh
curl -fsSL https://schematicx.ai/install.sh | sh
```

When it prints a command for your `PATH`, run that and open a new terminal. Then, in the folder of your clone, create a
home (default `$SCHEMATICX_HOME`, then `~/.schematicx`) and start it:

```sh
export GITHUB_TOKEN=your-github-key
schematicx init --example minimal
schematicx start
```

`init` asks on stdin for each value no flag gave (pass `--yes` to skip the questions) and prints an access token once.
Here it asks for "Local path to the repository": press Enter for the current folder, or give the folder of your clone.
It then asks for "GitHub owner/repo", with that repo's `origin` as the default: press Enter to keep it, or type it as
`owner/repo`.
`start` prints the address it serves; open it in a browser and sign in with the access token.

Now get a first answer from an agent:

1. In the repo on GitHub, create four labels, since Schematicx creates none: `factory:minimal` and `ready`, which start
   an issue, and `factory:answer` and `factory:done`, which Schematicx sets as it works.
2. Open an issue with a question about the code, and add `factory:minimal` and `ready` to it, signed in to GitHub as the
   account the key belongs to: labels added by anyone else start nothing until their login is in
   [`trusted_logins`](docs/definition.md#trusted-logins).
3. Within about a minute the issue shows on the page, where an agent reads the code and answers. Open the issue there,
   then its agent **Answer**, to read the answer.

`schematicx` with no command prints the full help.
`schematicx engine start` serves the same without a runner or a gateway of its own. `schematicx gateway start` then
holds the GitHub keys, `identities` and `may_merge` in its `gateway.yaml` ([docs/gateway.md](docs/gateway.md)), and
`schematicx runner start --gateway` runs agents, reaching only the gateway. The three share the key in
`SCHEMATICX_RUNNER_KEY` ([docs/runner-api.md](docs/runner-api.md)).

## Install a release

The quick start's install script picks the download for your system (macOS or Linux, arm64 or amd64), checks it against
the release's checksums and installs `schematicx` into `~/.local/bin`, or into `SCHEMATICX_INSTALL_DIR` when that is
set. It changes no shell file itself. When a bare `schematicx` would not run the program it installed, because the
folder is not on your `PATH` or an older copy comes first, it prints one command that fixes this for good, chosen by the
shell in `$SHELL`: for zsh it adds an `export PATH` line to `~/.zshrc`, for bash to `~/.bash_profile` on macOS or
`~/.bashrc` on Linux, and for any other shell it prints the line for you to add to that shell's own startup file. Run
it, then open a new terminal. Set `SCHEMATICX_VERSION` to install a given release:

```sh
curl -fsSL https://schematicx.ai/install.sh | SCHEMATICX_VERSION=v0.1.0 sh
```

Releases also come as downloads of the built binary for each platform. `schematicx version` prints the release tag and
commit a program was built from, or, for a build from source, that it was built from source and, when available, its
commit. The macOS binaries are not signed, so after a download in a browser run `xattr -d com.apple.quarantine
schematicx` on the unpacked program, or download with `curl` or `gh release download`, which don't quarantine it.
[docs/releasing.md](docs/releasing.md) says how a release is made and how to verify a download.

## Build from source

Building from source needs Go at the version [go.mod](go.mod) names (1.27 now) and Node with npm for the web client in
[web/](web/package.json). The built binary needs neither. `make check` also needs `dash` and `sha256sum`: on macOS,
install `dash` and `coreutils` with Homebrew.

The Makefile has no build target: build the web client first, since the binary embeds `web/dist`, then the binary:

```sh
git clone https://github.com/schematicx/schematicx.git
cd schematicx
cd web && npm ci && npm run build && cd ..
go build ./cmd/schematicx
```

Then follow the [quick start](#quick-start) without its install, running the built program as `./schematicx` from this
folder. When `init` asks for the path to the repository, give the folder of your clone of the repo the factory works on.

## Sandbox

Agents run commands on their own, with your access to your machine. [docs/sandbox.md](docs/sandbox.md) shows how to
run Schematicx in a sandbox, with Docker Sandboxes (`sbx`) or another tool.

## Definitions

A definition is a folder of plain files describing the factories, their stations and where work goes next; the format
is in [docs/definition.md](docs/definition.md). Two examples ship with the binary, and
`schematicx init --example <name>` copies one into the home: [examples/minimal](examples/minimal) and
[examples/full](examples/full). `schematicx check [<folder>]` reads a definition folder, or every folder under `examples/`, and prints the next three runs of each schedule.

## Jira

Work can also start from a Jira Cloud site's tickets. Give `config.yaml` a `jira` block with the `site`, the `projects`
polled, each with its `key` and the `repo` its work is done in, the `trusted_account_ids` whose labels start work, and
optionally `token_env`, the variable holding the access (`JIRA_AUTHORIZATION` when left out). A ticket needs two labels,
both added by a trusted account: `factory:<key>` and the `starts_on.label` of the station to start at, such as
`factory:minimal` and `ready` for the `minimal` example. Work starts within about a minute or two. The gateway alone
reads the access, the base64 of `<name>@<domain>:<api-token>`; a gateway of its own takes `site` and `token_env` in its
`gateway.yaml`. A project's optional `statuses` names, per station key, the Jira status a ticket moves to when its work
arrives at that station, with `end` for once its pull request is merged, such as
`statuses: { build: In Progress, review: In Review, end: Ready for QA }`; without `statuses` no ticket is moved. A
station key no factory has is refused at start and by `schematicx check`. Its optional `subtask_statuses` names the
status a part's sub-task moves to when the part is merged and when it is skipped, such as
`subtask_statuses: { done: Done, dropped: Won't Do }`; without it sub-tasks stay where they are. Either way the
factory's own record of a part, not its sub-task's status, decides whether it is merged or skipped. The factory also
comments each pull request's link on the ticket; `minimal` opens no pull request, so its tickets never reach `end`'s
status.
See [docs/engine.md](docs/engine.md#jira) and [docs/gateway.md](docs/gateway.md#jira).

## Agents and accounts

**Agents and accounts.** Agents run on each provider's official CLI, today Claude Code and Codex, with that CLI's own
login. Schematicx never handles provider credentials. See [providers](docs/providers/) to set up each provider's CLI and
sign in.

## Connect over MCP

The factory has an MCP endpoint, so an agent can look after it from outside: list work items, read runs, retry,
reply. It is a standard remote MCP server with OAuth sign-in, at the address `start` printed with `/mcp` after it.
Any MCP client that supports remote servers with OAuth can connect.

<details>
<summary>Claude Code</summary>

Add it before you start Claude Code, which reads its MCP servers only at start:

```sh
claude mcp add --transport http -s user schematicx http://localhost:7243/mcp
```

Then run `/mcp`, choose **schematicx** and **Authenticate**.

</details>

<details>
<summary>Codex</summary>

```sh
codex mcp add schematicx --url http://localhost:7243/mcp
codex mcp login schematicx
```

</details>

Your browser opens the factory's Allow page. Choose what the connection may do, **Read only**, **Read and write** or
**Full access**, and for how long, then click **Allow**. A connection can't be changed or revoked yet, only left to
expire.

**Agent in a sandbox or over SSH.** After Allow, the browser shows "This site can't be reached": it is sent back to
`localhost`, and the agent isn't on your browser's machine. Copy the URL from the address bar and paste it where the
agent's sign-in asks for it. The URL holds a one-time sign-in code, not a token: it works once, expires within minutes,
and only the agent that started the sign-in can use it. Paste it into the sign-in prompt rather than a chat, so it
stays out of the conversation.

The tools, the access levels and what each override checks are in [docs/factory-mcp.md](docs/factory-mcp.md).

## Docs

- [docs/definition.md](docs/definition.md): the definition format, its stations, tools and outcomes.
- [docs/engine.md](docs/engine.md): how the engine takes a work item through its factory.
- [docs/gateway.md](docs/gateway.md): `schematicx gateway start`, the gateway on its own for an engine started with
  `engine start`: `gateway.yaml`, the shared key, and what it passes on and refuses.
- [docs/runner-program.md](docs/runner-program.md): `schematicx runner start`, a runner on its own for an engine
  started with `engine start`, and the relay its agents reach the engine through.
- [docs/web-api.md](docs/web-api.md): what the client reads to show a work item and its agents.
- [docs/factory-mcp.md](docs/factory-mcp.md): the factory's MCP endpoint, signing in, its tools and what each
  override checks.
- [docs/releasing.md](docs/releasing.md): picking a version, pushing its tag, what the release workflow does and
  verifying a download.
- [docs/sandbox.md](docs/sandbox.md): running Schematicx without a sandbox, in one made with `sbx`, or in another tool's.
- [docs/providers/](docs/providers/): how to install and sign in to each provider's CLI, and the provider's terms.

## Licence

MIT; see [LICENSE](LICENSE).
