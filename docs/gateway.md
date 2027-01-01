# The gateway program

`schematicx gateway start` runs the gateway as a program of its own, beside an engine started with
`schematicx engine start` and runners started with `schematicx runner start`. It is the only one of the three that
holds GitHub's keys, so it can sit where no agent reaches it, and the engine holds none.

```sh
SCHEMATICX_RUNNER_KEY=<key> GITHUB_TOKEN=<token> schematicx gateway start [--dir <folder>]
```

- `--dir` is the gateway's folder, `$SCHEMATICX_GATEWAY_HOME` when not given, then `~/.schematicx-gateway`. It holds
  `gateway.yaml` and the gateway's copies of the repos under `copies/`. The gateway takes an exclusive lock in it
  (`.gateway.lock`), so a second `gateway start` on the same folder is refused.
- `SCHEMATICX_RUNNER_KEY` is the key shared by the three programs. Without it the command exits 1 naming the variable.
- It prints the address it serves runners on, and serves until SIGINT or SIGTERM.

## gateway.yaml

```yaml
# <dir>/gateway.yaml
engine: http://engine.internal:7243
listen: 127.0.0.1:7244
token_env: GITHUB_TOKEN
repos: [acme/widgets]
may_merge: [acme/widgets]
identities:
  altair:
    token_env: ALTAIR_GITHUB_TOKEN
```

- `engine` (required) is the engine's `http` or `https` address, without a query or a fragment.
- `listen` is the address runners reach the gateway at; `127.0.0.1:7244` when left out.
- `token_env` names the variable holding the main GitHub token; `GITHUB_TOKEN` when left out. The gateway reads only
  that variable: there is no `gh auth token` fallback. It may not start with `SCHEMATICX_`.
- `repos` (at least one) are the repositories, as `owner/repo`, the gateway keeps copies of and serves. Each repo in the
  engine's `config.yaml` must be among them.
- `may_merge` are the repositories whose pull requests the gateway merges; none when left out. Each must be in `repos`.
- `identities` are the GitHub identities stations may post as, as in [engine.md](engine.md#identities), in the order
  their reviewers are listed. A key comes only from an environment variable: an identity with `token_command` is
  refused, naming it. `schematicx check --home <home> --gateway <dir>` checks a definition's names against them,
  and that the gateway serves each repo of `config.yaml`; a home without `config.yaml` is then an error.

An unknown key, a missing `engine`, no repo, or an identity with `token_command` exits 2 naming what is wrong. A folder
without `gateway.yaml` exits 1 naming the file.

A copy's place on GitHub is `https://github.com/<owner>/<repo>.git`, from the repo's name; `SCHEMATICX_GITHUB_GIT_ROOT`,
when set, stands in for `https://github.com`.

### Jira

```yaml
# <dir>/gateway.yaml
jira:
  site: https://example.atlassian.net
  token_env: JIRA_AUTHORIZATION
```

A `jira` block lets the gateway read a Jira Cloud site for the engine ([engine.md](engine.md#jira)), move its
issues and comment on them; without it the gateway answers every call on Jira with an error saying it holds no Jira
access.

Besides its reads, the gateway offers the engine fixed actions on an issue, which a run's key cannot call:

- `GET /gateway/v1/jira/issues/{key}/transitions` lists the moves Jira offers the issue from its status: each one's
  id, the status it leads to with its category, and whether it asks for a required field without a default.
- `POST /gateway/v1/jira/issues/{key}/transitions` with `{"id":"21"}`, an id of digits, moves the issue by that
  transition.
- `GET /gateway/v1/jira/issues/{key}/comments?startAt=<n>` lists one page of the issue's comments after the first `n`,
  oldest first, each with its id, author's accountId and body, and how many there are in all.
- `POST /gateway/v1/jira/issues/{key}/comments` with `{"body":{…}}`, a document in Jira's format of at most 256 KiB,
  comments on the issue and answers the comment's id.
- `GET /gateway/v1/jira/projects/{project}/issuetypes` lists the issue types that can be created in the project, each
  with its id, name and whether it is a sub-task type.
- `POST /gateway/v1/jira/issues` with `{"project":"ABC","issueType":"10003","parent":"ABC-12","summary":"…",
  "description":{…}}` creates an issue: a project key, an issue type id of digits, a parent key for a sub-task, a
  summary of 1 to 255 characters and a document in Jira's format of at most 256 KiB. It answers the issue's id and key.
- `POST /gateway/v1/jira/issues/{key}/blockers` with `{"blocker":"ABC-13"}` adds a Blocks link from the blocker to
  the issue.

The engine moves a ticket to the status its project's `statuses` names for each station its work item arrives at, and
for `end` only once its pull request is merged, only by a move that asks for no field and never out of Jira's done
category; a missing move is logged once. Without `statuses` it moves no ticket. It comments each PR's link on a ticket
once either way. The access's
account needs Jira's Browse projects, Transition issues and Add comments permissions in the project, and Create issues
and Link issues for the sub-tasks Plan creates ([engine.md](engine.md#jira)).

- `site` (required) is the site's `https` address, as in the engine's `config.yaml`.
- `token_env` names the variable holding the access; `JIRA_AUTHORIZATION` when left out. It may not start with
  `SCHEMATICX_` nor be a variable a GitHub token is read from: the main or an identity's `token_env`, `GITHUB_TOKEN`,
  `GH_TOKEN` or their `_ENTERPRISE_` forms.

The variable holds the base64 of `<name>@<domain>:<api-token>`, the account's e-mail address and an Atlassian API
token joined by a colon. The gateway sends it unchanged as `Authorization: Basic <value>`, and reads it once at start:
an unset or empty variable stops the gateway, naming it. The access never appears in a log or an error.

```sh
JIRA_AUTHORIZATION="$(printf '%s' '<name>@<domain>:<api-token>' | base64 | tr -d '\n')" schematicx gateway start
```

## The shared key

The three programs share one key, in `SCHEMATICX_RUNNER_KEY`:

- The gateway takes the engine's board of gateway jobs (`internal/gatewayjobs`) at `engine` with it, as
  `Authorization: Bearer <key>`. The engine's jobs carry the same key to the gateway.
- Runners call the engine's runner API with it, through the gateway, which passes it on unchanged.

`schematicx start`, which runs the three in one program, keeps its own random keys.

## What it takes and announces

The gateway never waits for a call from the engine: it takes the engine's jobs from the board, as the gateway of
`schematicx start` does in its own program. Before its first take it announces its settings with
`PUT /gateway-jobs/v1/settings`: its identities' names, in the order `gateway.yaml` writes them, `may_merge` and
`repos`. An engine answers a take 428 until it has them, so after the engine starts again the gateway announces them
once more before it goes on taking. While the engine cannot be reached, the gateway tries again, waiting up to 5 s.

A gateway that starts again takes the place of the one before it. The jobs that one took and never answered fail at the
engine with an unknown outcome and are not handed out again, and what a run whose grant goes on had handed in stays in the
copies for its push. The engine names the login it first heard for an identity with each call as that identity, so a
gateway started again with a token of another login refuses it as [engine.md](engine.md#identities) says. To let an
identity post as another login, stop both the engine and the gateway before starting them again.

The gateway refuses the merge of a pull request in a repo `may_merge` does not list before anything reaches GitHub,
with an error the engine reads as `*gateway.MergeNotAllowedError`.

## What it passes on and refuses

On `listen` the gateway serves runners, and only:

- its copies of the repos under `/git/`, to a granted run's key, as in [engine.md](engine.md#the-gateway);
- the runner API under `/runner/v1/` and the agents' MCP calls under `/mcp/`, passed on to `engine` with their path,
  query, body and headers unchanged, the caller's `Authorization` among them. When the engine cannot be reached at
  all, the call answers 503 with `Schematicx-Not-Taken`, as nothing of it reached the engine, so a runner's relay holds
  it; a call whose answer is lost answers 502.

Everything else answers 404 without reaching the engine: the gateway's own API under `/gateway/v1/`, the board under
`/gateway-jobs/v1/`, the app and its API under `/api/`.

A runner names the gateway as its one address with `--gateway` ([runner-program.md](runner-program.md)).

The gateway calls the engine at the name in `engine`, so the engine takes `/mcp/{token}` under any `Host`; the rest of
its app and API wants its own address.

## Stopping

At SIGINT or SIGTERM the gateway takes no new call for the engine: each answers 503 with `Schematicx-Not-Taken`, so a
runner or its relay sends it again. It cuts the runners' held takes and lease extensions, which are safe to send again,
and lets the other calls it took end for up to 30 s, still carrying out the engine's jobs, as such a call may need one for
its answer. Then it takes no more jobs, and those under way have up to 30 s to end, so a write GitHub is handling gives its
own answer; one still going then is ended, and the engine is told that its outcome is unknown. A job it did not take stays
on the engine's board for the gateway's next start.

When the engine refuses the key, the gateway exits 1 naming the variable, after the jobs under way had the same 30 s.

An engine that stops while its gateway is away waits up to 35 s for it to answer the last calls, such as the end of a
run's grant, and then exits without their answers.
