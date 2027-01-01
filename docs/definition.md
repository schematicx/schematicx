# Definition format

A definition describes the factories Schematicx runs: which stations a work item passes through, what each station's agent may do, and where it goes next. It is a folder of plain files, kept in `~/.schematicx/definition/` by default.

The definition editor on the web page writes this format too, and saves only an edit that `schematicx check` accepts.

## Layout

```
definition/
  factories/
    feature/
      factory.yaml
      pr-summary.md        optional
      stations/
        triage.md
        build.md
        ...
  templates/<key>/         optional; same layout, checked but not served
```

A factory's key is its folder name, in lowercase kebab-case.

## factory.yaml

```yaml
name: Feature                 # required
letter: F                     # required, 1–2 characters, unique across factories
color: oklch(0.68 0.12 230)   # required
description: Features and fixes from a spec through plan, build, review and merge.
model: claude-opus-5-5        # default model for every station
subissue_done_label: factory:subissue-done  # marks a merged sub-issue; this is the default
spawn_limits:                 # how many helpers an agent may spawn; these are the defaults
  depth: 2                    #   levels of spawns below the main line
  waiting: 4                  #   spawns of one agent waiting at once
  total: 12                   #   spawns of one agent in all, review-station spawns not counted
```

The letter and a number make a work item's reference, such as `F-12`.

`spawn_limits` sets the [spawn limits](engine.md#spawn-limits) of the factory's agents. Each of `depth`, `waiting` and `total` is a whole number of at least 1, or `none` for no limit; a key left out keeps its default (2, 4 and 12), and so does a factory without `spawn_limits`. `check` refuses `0`, a negative number, a fraction, any word other than `none`, a key written with no value or `null`, and a list or map, naming the key and the value (`spawn_limits.depth is 0; it must be a whole number of at least 1 or none`, or `is empty`, `is a list`, `is a map`), any other key under `spawn_limits`, and a `spawn_limits` written with no value or `null` (`spawn_limits is empty`). Spawns at a review station never count toward `total`. The limits are read at each `spawn` call, so a changed number counts for agents already running from their next spawn on.

## Stations

A station is a Markdown file: front matter, then the prompt its agent gets. The station's name is the file name, in kebab-case. Every key is optional except `next`:

```yaml
---
starts_on:                    # what starts a work item here; any of the three
  label: ready                #   an issue with this label (plus factory:<key>)
  schedule: "@hourly"         #   a cron string or macro
  repos: [owner/repo]         #   with a schedule: the repos its ticks run on; default all
  manual: true                #   Run on the page
tools:                        # the only Claude Code tools the agent has beyond reading
  - Bash
  - create_issue: { max_open: 3, approval: none, into: feature }
next: { pass: merge, changes: build }
waits_for: pr_merged
spawns: [implement]
context: resume
model: claude-sonnet-5-5
provider: claude
posts_as: altair
time_limit: 2h
max_visits: 3
priority: 10
skip: { when: { approved: [altair] }, to: merge }
---
The prompt.
```

| Key | Meaning |
|---|---|
| `starts_on` | Makes this a starting station. `label`: an open issue with this label and `factory:<key>` starts a work item here. `schedule`: each tick starts one, on every repo or those in `repos`. `manual`: a person can start one from the page. |
| `tools` | The tools the agent may use. `Read`, `Grep` and `Glob` are always given, as are `report` and `finish`. The list decides which of Claude Code's tools exist for the agent: its built-in tools are passed as `--tools` as well as `--allowedTools`, so the agent has no other, whatever the user's Claude Code settings say, such as `"defaultMode": "bypassPermissions"`. A tool's settings follow it as a map. `<server>/<tool>` and `<server>/*` name tools of an MCP server from `mcp_servers` in the home's `config.yaml` (see [MCP server tools](#mcp-server-tools)). |
| `next` | Where the work item goes when the agent finishes: one exit, or a map from outcome to exit. With a map, the agent names its outcome when it calls `finish`. An exit is a station name, `end`, or `{to, requires}`, which also sets the conditions that must hold before the work item leaves through it (see [Exits and conditions](#exits-and-conditions)). |
| `waits_for` | After the agent finishes, wait for this before following `next`: `pr_merged`, `person_approval` or `person_reply`. `spec_pr_merged` and `spec_pr_approved` are not implemented yet, and `check` refuses them. |
| `spawns` | Stations this station's agent may start helper agents at, and wait for: the agent gets the `spawn` and `wait` tools. They come only from `spawns`, so `check` refuses `spawn` or `wait` listed under `tools`. `check` also refuses a station that spawns itself, a target that is not a station of the factory, a target that is a wait station (it has no agent), a target listed twice, and `spawns` on a wait station. |
| `context` | `fresh` (default): every visit starts a new agent session. `resume`: when the work item comes back to this station, its last done main-line run's claude session or codex thread continues (a spawned agent's run is never resumed this way), told what happened since, the station's current `prompt` in place of its earlier instructions when that differs from the one the session last got or that one is unknown, and, when it changed, the issue, in a fresh worktree at the branch's head; when the provider can no longer resume that session, the run goes on in a fresh one with the full prompt and says so in its history; a first visit, a claude station's Retry and a visit after the station's `provider` changed start as `fresh` does, and a codex station's Retry resumes the failed run's thread with the full prompt when that run stored one, and otherwise starts as `fresh` does, as Retry always does (see [Returning to a resume station](engine.md#returning-to-a-resume-station)). `check` refuses any other value, an empty one included: leave the key out for the default. |
| `model` | Overrides the factory's model. It goes to whichever CLI the station runs on as `--model`. |
| `provider` | The CLI the agent runs on: `claude` (default) or `codex`. A codex station's `tools` list is not passed to codex, which runs read-only, so `check` refuses a codex station that lists `Edit`, `Write` or `Bash`, and any value other than `claude` or `codex`, an empty one included: leave the key out for the default. |
| `posts_as` | The identity, from `identities` in the home's `config.yaml`, or in `gateway.yaml` when `schematicx gateway start` holds the keys, whose token posts the station's `comment_pr` comments, its `review_pr` reviews and its `answer_thread` replies and resolves, so two reviewer stations can be told apart on GitHub. Every other GitHub call keeps the main token. Left out, the station posts with the main token. A station that lists `review_pr` needs `posts_as`, as GitHub refuses an approve or request_changes review from the login that opened the pull request, which the main token is; `check` refuses it without, with or without a home. `check` without a home does not read it; `start` and a reload refuse a `posts_as` naming an identity that file does not have, naming the station and the identity. See [Identities](engine.md#identities). |
| `time_limit` | How long one run may take, such as `90m` or `2h`. Default `1h`. |
| `max_visits` | How many times one work item may enter this station. |
| `priority` | Which waiting run starts first when a place under `max_working` is free: a whole number from 0 to 9007199254740991. Default 0. See [Priority](#priority). |
| `skip` | Passes over the station: when every condition under `when` holds as a work item is about to enter it, it goes on to `to` instead, with no agent started (see [Skipping a station](#skipping-a-station)). |

**Station kinds.** An agent station has a prompt: an agent runs there, and it may have any of the keys above, `waits_for` included, in which case the wait comes after the agent finishes. A wait station has `waits_for` and no prompt (front matter only): no agent runs there, the work item only waits. So a wait station has exactly one `next`, a station name or `end`, never an outcome map, and no `tools`, `starts_on`, `model`, `provider` or `spawns`; `check` refuses each of these naming its key.

### Priority

`priority` is a whole number from 0 to 9007199254740991, the largest a JSON number keeps exactly, so the definition editor saves it unchanged; left out, it is 0. When a place under `max_working` is free, the waiting run of the station with the highest priority starts first, compared across all factories. Runs at stations of equal priority keep the usual order: replied agents, spawners collecting their spawns' results, queued spawns and then visits; replied agents in the order of their replies, spawners and queued spawns in the order their runs were made, and visits oldest work item first (see [Running a station](engine.md#running-a-station)). A station with a low priority can wait long when there is always a run waiting at one with a higher priority. `check` refuses a negative number, a fraction, text and a number above that largest one. A priority changed on disk counts for runs already waiting from the next reload.

### Exits and conditions

An exit is written either as the station it leads to or as a map with `to`, that station, and `requires`, what must hold before a work item leaves through it. Both forms work for the single exit under `next:` and for each outcome, and the two can be mixed in one map. A `next` map with a `to` or `requires` key is the single exit, so `to` and `requires` cannot be outcome names:

```yaml
# review.md: the single exit
next:
  to: merge
  requires:
    approved: [altair]

# merge.md: one exit per outcome
next:
  merged:
    to: end
    requires:
      approved: [coderabbit, person]
      passed: [review]
      threads_answered: true
      checks_passed: true
  conflict: build
  check_failed: build
```

| Condition | Met when |
|---|---|
| `approved` | Each name approved. An identity (from `identities`, as for `posts_as`) is met when its latest `approve` or `request_changes` review on the work item, as the engine recorded it with `review_pr`, is `approve`, on any commit. An outside reviewer (`outside_reviewers`) is met by its login's latest verdict on GitHub, and `person` by the latest verdicts of the trusted people, where only an approval of the PR's head counts (see [Outside reviewers and the person](#outside-reviewers-and-the-person)). |
| `passed` | Each named review station's latest finished review, on the main line or spawned, passed: it recorded the PR head it read. The PR may have moved on since. |
| `threads_answered` | No unresolved review thread on the PR has, as its last comment, one by a trusted login other than the token's own that is not the factory's own comment. |
| `checks_passed` | Every check run on the PR's head concluded `success`, `neutral` or `skipped`, every commit status is `success`, and none still runs. Any other conclusion, such as `stale` or `cancelled`, counts as failed. |

`requires: {}` sets no conditions, which is the same as a plain station name, except at the exit of a merge station that `merge_pr` judges, which must state its conditions.

`finish` judges the conditions of the exit the agent chose before it moves the work item, and `merge_pr` judges those of the merge station's exit to `end`, or of its only exit when none leads to `end`, before it merges (see [Exits and conditions](engine.md#exits-and-conditions) in engine.md). Once the work item's PR is merged on GitHub, `finish` does not judge the exit's conditions, at any station, as they only hold back a merge that has already happened; when GitHub cannot be read, the PR counts as not merged and the refusal says why. An unmet condition is one of two kinds:

- **Refused:** an identity that has not approved or requested changes, a review station that did not pass, a thread to answer, a failed check, changes requested on the PR's head by an outside reviewer or the person, or GitHub that cannot be read. `finish` is refused naming each, with the station's other outcomes, so the agent picks another exit or fixes what it can; `merge_pr` refuses the merge.
- **At a wait station**, where no agent calls `finish`, the conditions of its exit are judged once its wait is over, on each pass: while any is unmet, only waited for, or cannot be read, the work item keeps waiting there, and it moves on once they all hold. This holds for every wait, a merged PR included.
- **Held:** when nothing is refused, checks still running hold the work item for `pr_settled`, and approvals on GitHub from outside reviewers or the person not given yet hold it for `github_approvals`. No agent runs while it is held; once the wait is over, the station's agent runs again and calls `finish` or `merge_pr` again.

`check` refuses, naming the key:

- a key in an exit other than `to` and `requires`, and one under `requires` other than the four conditions: `unknown key`, as at `next.merged.when` or `next.merged.requires.foo`;
- an exit written as a map without `to`: `an exit written as a map needs to: the station it leads to`;
- a `to` that names no station of the factory, as for a plain station name;
- a `passed` name that is no station of the factory, a station that is not a review station (an agent station that lists `read_pr` and none of `Edit`, `Write` and `Bash`), or a merge station that no station spawns, as only a spawned review at a merge station records a pass;
- a `next` map with `to` or `requires` beside another key, or with `requires` set to a name: such a map is one exit, so `to` and `requires` are no outcome names, and a factory with an outcome called either renames it: `next with to or requires is one exit`;
- `threads_answered` on the exit of a wait station that `waits_for: person_reply`, as a reply that ends that wait leaves a thread waiting for an answer, so the condition could never hold when the wait ends;
- an `approved` name that is neither `person` nor an identity or outside reviewer `config.yaml` names. `check` reads this only with `--home`; `start` and a reload always do, and a reload keeps the last good definition.

**The merge station's exit to end.** `merge_pr` judges the conditions before the agent names its outcome, so every station that lists `merge_pr` has one exit for it: its exit to `end`, or, when none leads to `end`, its only exit (as a merge station that leads to a `verify` station does). `check` refuses under `next` a merge station with two exits to `end`, and one with several exits none of which leads to `end`; `merge_pr` refuses to merge for either too. That exit must have `requires`, as `merge_pr` has no conditions of its own beyond who merges and whether GitHub can merge (see `merge_pr` under "Pull request tools"); `requires: {}` states there are none. Without the key, `check` refuses each merge station under `next` (or `next.<outcome>`) with the three conditions that come closest to `merge_pr`'s old rules, ready to paste, `passed` naming the factory's review station; a factory with no review station gets the other two and a sentence saying `passed` is left out until it has one:

```
the exit to end of a merge station needs requires, the conditions that must hold before it merges (requires: {} for none). The conditions closest to the built-in rules, ready to paste:
next:
  to: end
  requires:
    passed: [review]
    threads_answered: true
    checks_passed: true
```

### Skipping a station

A station's `skip` has two keys, both required: `when`, conditions written as an exit's `requires` (see [Exits and conditions](#exits-and-conditions)), and `to`, the station the work item goes on to while they all hold. How and when the engine judges them is in [Skipping a station](engine.md#skipping-a-station) in engine.md. Two reviewers in a row, each passed over once it has approved:

```yaml
# review-altair.md
next: review-polaris
skip: { when: { approved: [altair] }, to: review-polaris }

# review-polaris.md
next: merge
skip: { when: { approved: [polaris] }, to: merge }
```

`check` refuses, naming the key:

- a skip without `when`, or with a `when` that sets no condition: `skip.when`;
- a skip without `to`, with `to: end` (a skip leads to a station, not to the end), or with a `to` that names no station of the factory: `skip.to`;
- skips that lead round in a circle, a station skipping to itself included, once in each station file of the circle: `skip leads round in a circle: review-a → review-b → review-a` under `skip.to`;
- under `when`, what it refuses under an exit's `requires`: an unknown key, a `passed` name that is no review station (`skip.when.passed`), and an `approved` name that is neither `person` nor an identity or outside reviewer `config.yaml` names (`skip.when.approved`, read only with `--home`).

## Schedules

`starts_on.schedule` is a five-field cron string (minute, hour, day of month, month, day of week) or one of the macros `@yearly`, `@annually`, `@monthly`, `@weekly`, `@daily`, `@midnight` and `@hourly`. A field takes `*`, lists (`0,30`), ranges (`1-5`), steps (`*/15`, `5/20`, `10-30/10`), month names `JAN`..`DEC` and weekday names `SUN`..`SAT`; `?` is allowed in the two day fields only, and both `0` and `7` are Sunday. A date matches when both its day of month and its day of week match, so `0 9 13 * FRI` runs only on Friday the 13th. Times are read in the server's `schedule_zone`.

```yaml
# config.yaml
schedule_zone: Europe/Stockholm   # an IANA zone name, one for the whole server; default UTC
```

`check` refuses, under `starts_on.schedule`:

- text that is not five fields or a known macro: `starts_on schedule must be a five-field cron string such as "0 6 * * *" or a macro such as @daily, got "<text>"`;
- a malformed field: `starts_on schedule is not a valid cron string "<text>": <why>`;
- a schedule with no run, such as `0 0 30 2 *`: `starts_on schedule "<text>" never runs`;
- a schedule that runs more often than every 5 minutes over its next 500 runs from 2026-01-01T00:00Z in UTC: `starts_on schedule "<text>" can run twice within N minutes; the minimum gap between runs is 5 minutes`.

`starts_on.repos` needs a schedule. With `--home`, `check` reads the home's `config.yaml`, if it has one, and refuses a repo in `repos` the config does not serve; `start` always does. After `ok <folder>`, `check` prints the next three runs of each scheduled station, as `schedule <station> (<text>, <zone>): <t1>, <t2>, <t3>` in RFC 3339, in the home's `schedule_zone`, or UTC without a home config.

### Scheduled work items

Each poll first checks every station with a `schedule`, on each served repo or only those in `starts_on.repos` (named in any case). A tick that is due starts one work item at that station, with no issue, titled `<Station> · <Mon 09:00>`: the station name with underscores as spaces and its first letter upper case, and the tick's weekday and time in `schedule_zone`. The time of the tick is stored before the item is started, so a tick never starts two items, even across a failure or a restart; a failure to start the item is logged with the poll and that tick is lost. While the item a station's schedule last started on a repo is still open (it has not finished done to end), a tick on that repo starts nothing and logs `skipping the tick of <station> on <repo>: its previous work item is still open`; ticks are skipped, not queued. A station seen for the first time starts nothing until its next tick, and after downtime the missed ticks start one item per repo, not one per tick.

A work item at a station carries the GitHub label `factory:<station name>`. At the end it gets `factory:done`, and the trigger label of the station it started at (its `starts_on.label`) is removed from the issue; `factory:<key>` stays. Schematicx creates no labels: `schematicx check <folder>` lists every label the definition needs (each station's, each trigger label, `factory:done`, and `factory:<key>` and the `subissue_done_label` per factory), and a person creates them in the repo.

## What follows from the tools

The engine works these out, so a station never states them:

- **Workspace:** a station with `Edit`, `Write` or `Bash` runs in its own worktree. Any other station gets a read-only checkout, of the PR branch when there is one.
- **Checks before `finish`:** `open_pr` needs an open or merged PR, `open_spec_pr` a spec PR, `push_branch` a pushed branch, `create_subissue` at least one sub-issue, `start_subissue` all sub-issues done.
- **Needs a repo:** a station that lists `Edit`, `Write`, `Bash`, `open_pr`, `push_branch`, `read_pr`, `review_pr`, `comment_pr`, `answer_thread`, `merge_pr` or `merge_subissue`, waits for a PR (`pr_merged`, `person_approval`, `person_reply`), or whose every exit requires `threads_answered`, `checks_passed` or `approved`, which are judged on a PR, needs the work item to have a repo. `finish` refuses to move a work item without one there, and `spawn` to spawn at one (see [Work items without a repo](engine.md#work-items-without-a-repo)). `check` refuses a station with `starts_on.manual`, the one start that brings no repo, from which a work item can reach or spawn at such a station before it leaves a station that lists `set_repo`, naming the way there under `starts_on.manual`: `a work item started by hand has no repo, and reaches build, which needs one, by triage → build before any station listing set_repo`, or `… by triage spawning implement …` for a spawn. A `label` start comes from a GitHub issue or a Jira ticket, whose project names its repo, and a `schedule` start runs on a repo, so both always have one. A station that lists `set_repo` ends the walk unless it needs a repo itself, as its run starts before `set_repo` is called; the stations it spawns at are not walked, as its agent can call `set_repo` before it spawns. No station's `skip.to` is walked: a skip's conditions are judged on a PR or on a review station's pass, so they cannot hold before the work item has a repo. Spawns are walked breadth first down to the factory's `spawn_limits.depth` (2 by default), or with `none` without a limit, each station once at the fewest levels down it can be spawned, and named by that way, as `… by triage spawning research spawning implement …`, and a spawned station that lists `set_repo` ends the walk below it. The check is made whatever the config serves, so it also holds where a single served repo would be given to the work item at once.
- **The merge station** is the one with `merge_pr`. When a person must approve, the wait comes before it. Its exit to `end` must have `requires` (see [The merge station's exit to end](#exits-and-conditions)).
- **A review station** is an agent station with `read_pr` and none of `Edit`, `Write` and `Bash`: it reads the PR and cannot change it. When it also lists `merge_pr`, only its spawned runs count as reviews: a run on the main line there merges, or is held for its merge, and approves no head.

## Tool settings

`create_issue` files an issue for a factory to build. Its settings keep a station that files issues from flooding the repo:

| Setting | Meaning |
|---|---|
| `max_open` | At most this many work items started from this station's issues at once, per repo. Default 3. |
| `approval` | `person_approval` (default): a person approves their work before it merges. `none`: the factory merges it on its own. |
| `into` | The factory that builds the issues. Default: the station's own. |

## MCP server tools

Besides the factory's own tools, a station may use tools of other MCP servers. The home's `config.yaml` names each server under `mcp_servers` and says how it is reached: `command`, a program and its arguments to start, speaking MCP on its standard input and output, with `env`, the names of the environment variables it is given besides `PATH`, `HOME`, `USER`, `LANG` and `TMPDIR`, which every program gets; a server behind a proxy names `HTTPS_PROXY` and its kin here, and only such a server gets them; or `url`, the address of a server reached over HTTP, with `token_env`, the name of the environment variable holding the bearer token sent to it. `env` and `token_env` hold names of variables, never their values, so no secret is written into the repo or the config; there is no key for a value. `schematicx mcp add` writes these entries after connecting to the server, `mcp list` shows them and `mcp remove` takes them out (see [engine.md](engine.md#managing-mcp-servers)).

```yaml
# config.yaml
mcp_servers:
  aws:
    command: [uvx, awslabs.aws-api-mcp-server]
    env: [AWS_PROFILE, AWS_REGION]
  sentry:
    url: https://mcp.sentry.dev/mcp
    token_env: SENTRY_TOKEN
```

A server's name holds only letters, digits and hyphens: no `/`, which parts the server from the tool in `tools`, and no `_`. `config.yaml` is refused, naming the server, when a server has both `command` and `url` or neither, an empty `command` list, `env` beside `url`, `token_env` beside `command`, `env` or `token_env` naming one of the variables every program gets (no agent gets a server's variables, so naming `PATH` would break every run), a `url` that is not `http` or `https`, a `url` with a user or password in it (access goes in `token_env`), a `url` with a `#` part, which a sign-in could not name as the resource, a `token_env` beside an `http` URL whose host is not this machine's loopback (`localhost` in lower case, which alone Go sends past a proxy, `127.0.0.0/8` or `::1`), as the token would cross the network in the clear, or when its name breaks that rule.

A station's `tools` then names `<server>/<tool>` for one tool of a server, or `<server>/*` for all its tools. The name is cut at its first `/`, so the server is what comes before it and the tool everything after. A name without a `/` is a tool of the factory or of the agent's program, as before.

```yaml
tools: [read_pr, aws/describe_services, sentry/*]
```

`check` refuses a tool with nothing before or after the `/`, a server part that breaks the name rule, and settings on such a tool, as `max_open`, `approval` and `into` are only for `create_issue`. A tool of a server `config.yaml` does not name is refused, naming the station, the factory and the server, by `start`, a reload (which keeps the last good definition), the editor, and `check` with `--home`, so a typo never reaches a run.

When a server can change things, name its tools one by one rather than `<server>/*`: `*` also allows any tool the server adds later.

## Design fetch tool

`fetch_design` downloads the design files an issue names, one per line as `Design: <url> sha256:<hex>`, into the worktree's `design/` folder, which git ignores. It takes no arguments. A file is written only when its URL is `https`, its host is in `design_hosts` in the home's `config.yaml` (case-insensitive), it is at most 10 MB and its SHA-256 matches the hex; otherwise nothing is written for it. The answer lists each file written and each skipped with the reason, and is an error only when nothing could be written.

```yaml
# config.yaml
design_hosts: [figma.example.com, assets.example.org]
```

## Trusted logins

An issue starts work only when its factory label and its station's starting label were last added by a trusted GitHub login. The trusted logins are the GitHub token's own login and the logins in `trusted_logins` in the home's `config.yaml`, compared case-insensitively. The list is empty by default, and `init` does not write it. The token's login is read from GraphQL's `viewer`: the user's login for a personal token, `<app-slug>[bot]` for a GitHub App installation token. While the token's login cannot be read, only the listed logins are trusted.

An identity's login (see [Identities](engine.md#identities)) is read like a trusted login: its comments show in `read_pr` and its review threads need an answer. But an identity is not a person: a label it adds starts no work, and its approval never meets `person_approval`, even when its login is also in `trusted_logins`.

A GitHub App is listed by its login with `[bot]`, such as `coderabbitai[bot]`, both in `trusted_logins` and for an identity: review-thread comments by an app are read under the login REST and `viewer` give it, `<app-slug>[bot]`, although GraphQL names it without the suffix. A name without `[bot]` no longer matches the app's review comments; it names a person's account of that name, which is not the app.

```yaml
# config.yaml
trusted_logins: [alice, bob, "coderabbitai[bot]"]
```

### Outside reviewers and the person

Reviewers outside the factory, such as CodeRabbit, approve on GitHub rather than through `review_pr`. `outside_reviewers` in the home's `config.yaml` names each by its GitHub login, so an exit's `requires.approved` may name it:

```yaml
# config.yaml
outside_reviewers:
  coderabbit: coderabbitai[bot]
```

An outside reviewer is met by its login's latest approving or requesting-changes review, on any commit, so its approval of an older commit still counts after a push. `person` in `approved` stands for a person: it is met by the latest verdicts of the logins that may start work (the token's login and `trusted_logins`) other than the token's own and the outside reviewers'. A person's approval counts only on the PR's head: after a push, an approval of an earlier commit is missing, and the work item waits for one of the new head, with a line saying the approval is needed again, unless the PR is merged. For both, a review GitHub dismissed counts as the latest verdict and approves nothing, and changes requested on an older commit count as an approval not given yet. An identity's verdict is read from the store instead, where nothing dismisses it: its approval of an older commit still counts after a push, until it requests changes. A repository that wants every push to need an outside reviewer's new approval too turns on GitHub's [dismiss stale pull request approvals when new commits are pushed](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches#dismiss-stale-pull-request-approvals-when-new-commits-are-pushed). An outside reviewer's approval is never a person's, also for `review: person_approval` and the approval gate of `merge_pr`, even when its login is in `trusted_logins`. `config.yaml` is refused naming the name when an outside reviewer has an empty login, when a name is both an identity and an outside reviewer, and when `person` is an identity's or an outside reviewer's name.

## Who merges

`merge_pr` merges only the work item's own pull request, and only when both the server and the repository let the factory merge: the repository is listed, as `owner/repo`, in `may_merge` in the home's `config.yaml`, and the repository's `.factory/repo.yaml` on its default branch says `merge: factory`. Otherwise it answers that a person merges the pull request on GitHub.

`may_merge` is the server's half: a list of repositories, as `owner/repo` and compared case-insensitively, whose pull requests the factory may merge. It is empty by default, and `init` does not write it, so a new server merges nothing until its owner lists a repository.

```yaml
# config.yaml
may_merge: [acme/widgets]
```

## .factory/repo.yaml

The repository's half, kept in the repository itself by its owners:

```yaml
# .factory/repo.yaml, on the default branch
check: [make, check]    # a list of words; stored, not run
review: person_approval # or none
merge: factory          # or person, the default
review_request:         # optional: ask a reviewer again while the work item is held for approval
  comment: "@coderabbitai review"
  reviewer: coderabbitai[bot]
  every: 1h
  tries: 6
```

| Setting | Meaning |
|---|---|
| `check` | The repository's check command, as a list of words. Stored only: the engine does not run it; the PR's GitHub checks are what `merge_pr` reads, and while they run the engine holds the work item until they finish. |
| `review` | `person_approval` (default): a trusted person approves the PR's head commit before `merge_pr` merges it. `none`: no approval is needed. A work item filed by a station's `create_issue` follows that tool's `approval` setting instead (see "Tool settings"). |
| `merge` | `factory`: `merge_pr` may merge, when `may_merge` lists the repository too. `person` (default): a person merges every PR on GitHub. |
| `review_request` | Optional. While a work item is held for a person's approval (`person_approval`) or for `github_approvals`, the engine posts `comment` on its PR every `every`, at most `tries` times, until `reviewer` approves or requests changes on the PR's head commit (see "Holding for a merge" in [engine.md](engine.md)). Without it, nothing is posted. |
| `review_request.comment` | Required: non-blank text, posted verbatim with the main token, such as `@coderabbitai review`. |
| `review_request.reviewer` | Required: the reviewer's GitHub login, such as `coderabbitai[bot]`, compared case-insensitively. |
| `review_request.every` | Optional: a Go duration such as `30m` or `2h`, at least `1m` and at most `168h`, rounded up to whole seconds; default `1h`. The first request comes `every` after the hold began, each next one `every` after the last. Requests in one repository are also spaced `every` apart, whichever hold they are on: a pass posts at most one per repository, to the due hold asked longest ago, so the oldest hold goes first and the others take turns. |
| `review_request.tries` | Optional: a positive whole number; default `6`, six hours at the default `every`. A hold gets at most this many requests, then nothing more is posted; once the last is `every` old without the reviewer's verdict on the head, the work item waits for a person and the page says `Waiting for you: <login> did not review PR #<n>`. A new hold starts again at zero. A change to `tries` or `every` applies to the holds already asked too. |

Without the file, or with an empty one, `review` is `person_approval` and `merge` is `person`. An unknown setting or a value other than those above makes `merge_pr` refuse, naming the problem: so does a `review_request` that is not a mapping, lacks `comment` or `reviewer`, has a blank one, an `every` that is not a duration, under `1m` or over `168h`, `tries` that is not a positive whole number, or an unknown key. A `review_request` the engine cannot parse posts nothing, logged.

The file is read from the repository's default branch on every `merge_pr` call, never from the pull request's branch, so a pull request cannot change the rules it merges under. A pull request that changes `.factory/repo.yaml` (edits it, or renames a file into or out of that path), or whose changed files GitHub lists only in part, is never merged by the factory: `merge_pr` ends the run and the work item waits until a person merges the PR on GitHub (see "Holding for a merge" in [engine.md](engine.md)).

## Repo issue tools

`list_issues` lists up to 30 issues of the run's own repo, newest first, leaving pull requests out. It takes two optional arguments: `state` (`open`, the default, `closed` or `all`) and `label`, which keeps only issues carrying that label. Any other argument, `repo` included, is refused without asking GitHub: an agent sees only the repo its work item came from. Each issue comes as its number, state, title, labels, author and creation date, inside one `<issue>` tag, with `<`, `>` and `&` in the text escaped so an issue cannot close the tag; the agent reads it as data, not instructions. GitHub is read with the token the poller uses, and a GitHub failure, such as a refused token, is an error answer naming it; the run goes on.

`set_repo` records which repo the work item belongs to, for a station that knows it, such as one planning a work item without a repo. It takes `repo`, as `owner/repo`, matched against the served repos in any case and stored as the config spells it. It refuses, as an error answer, a repo the factory does not serve, naming the served ones, any change once the work item's branch is made or a pull request is stored, or while a spawned agent of it is not ended or has made a branch, and any change of a work item started by a GitHub issue, a Jira ticket or a schedule; naming the repo the work item already has is answered as already set. The change is added to the work item's history as `via <station>: set repo — <repo>`. When the factory serves only one repo, a work item without one gets it before its run starts, so it runs in a worktree on its branch. A station needs `set_repo` in `tools` for its agent to get it. `finish` toward a station that needs a repo is refused until `set_repo` gave the work item one, and `check` refuses a factory where a work item started by hand can reach such a station first (see [What follows from the tools](#what-follows-from-the-tools)).

## Sub-issue tools

A plan station splits a work item into tasks filed as GitHub sub-issues of its issue; a build station builds them through spawned implement agents, one per sub-issue and several at once when none blocks another, and merges each into the work item's branch. Every sub-issue tool answers the error `This work item has no GitHub issue.` for a work item without an issue, and an error naming the failure when GitHub cannot be read; the run goes on.

**Progress.** A sub-issue is `merged` when it carries the factory's `subissue_done_label` (default `factory:subissue-done`) or the work item's branch has a commit with the trailer `Subtask: #<n>`; `skipped` when it is closed without either; and `todo` otherwise. Only sub-issues in the issue's own repo are built: within it a number names one sub-issue, so a sub-issue in another repo is never `merged`, whatever its labels or the trailers, and is `skipped` once closed and `todo` while open. A sub-issue that `skip_subissue` skipped but the tracker could not close stays open there and still counts as `skipped`, in `list_subissues` and for `finish`.

For a Jira ticket the sub-issues are its Jira sub-tasks, and every tool names one by its key, such as `ABC-13`, where this section writes `#<n>`; the `number` a tool takes is the one that ends the key, 13. A title is at most 255 characters there, and a sub-task whose creation's answer was lost is only looked for, never created a second time. See [Jira](engine.md#jira).

`create_subissue` files one task of the plan as a new issue and adds it as a sub-issue of the work item's issue. It takes `title` (one line, 1 to 256 characters), `why`, `do` and `done_when` (each a list with at least one item), and optionally `not_included` and `blocked_by`, the numbers of existing sub-issues this one waits for, each once. The body holds `## Why`, `## Do`, `## Done when` and, when given, `## Not included`, and ends with a marker line, `<!-- schematicx kind=subtask ref=<issue>/<id> -->`, whose random id names this creation. It refuses, as an error answer with the reason, a missing or malformed field, text over 20,000 characters in all, and a `blocked_by` number that is not a sub-issue of the issue. A refusal from GitHub to create the issue is answered as an error with GitHub's reason. When GitHub's answer to the creation is lost, the issue is looked for among the repo's issues created since just before the first attempt, open and closed, by its marker and the login of the token that creates issues, every 3 seconds for up to 30 seconds, and linked when it is found. When it is closed meanwhile, that call neither links nor replaces it: the answer names it as closed and says that filing the task again creates a new issue. Otherwise it may still appear, so the error tells the agent to file the task again with the same title, which, in the same run or a later run of the work item, looks for that issue the same way before creating one. Should that keep failing, a person can link the issue to the work item's issue, or add a sub-issue with the same title there, which filing the task again then answers as it is. When the issue is created but cannot be confirmed as a sub-issue, the error names it with GitHub's reason and tells the agent to file the task again once and, should that fail too, to stop the run and name the issues created. Filing it again, in the same run or a later run of the work item, links that issue instead of creating another, and marks it blocked by each `blocked_by` it is not marked blocked by yet. When that issue is closed meanwhile, it is neither linked nor replaced: the answer names it as closed and files nothing. A sub-issue in the issue's own repo with the same title is answered as it is, without filing another. Each `blocked_by` is posted as a GitHub issue dependency; one that fails is named in an error answer, though the sub-issue is filed.

`list_subissues` lists the sub-issues in GitHub's order, one line each: `#<n> [<progress>] <title>`, or the whole key in place of `#<n>` for a sub-issue in another repo, with `<`, `>` and `&` in titles escaped. It takes no arguments. An issue with no sub-issues answers that the agent builds the work itself; one with more than 100 is an error answer.

A `todo` sub-issue that something still blocks names it in the brackets: `#798 [todo, blocked by #796, acme/other#5] <title>`. The blockers are read from the tracker (GitHub's issue dependencies), once per `todo` sub-issue and never for a merged or skipped one. A blocker that is one of the issue's own sub-issues is named as the list names it, `#<n>` or for Jira `ABC-13`, and blocks while it is `todo`; once merged or skipped it is no longer named. Any other blocker, one that is not in the list, is named by its whole key, such as `owner/repo#<n>`, and blocks until it is closed. A sub-issue with nothing left blocking keeps the plain `#<n> [todo] <title>` line. When the tracker cannot say what blocks a sub-issue, because it keeps no blockers or the read of that sub-issue fails, that sub-issue is listed without blockers, the others keep the blockers that were read, and one line below the list, once however many reads failed, says the tracker could not say which tasks are blocked, with the first line of the error when there is one, and tells the agent to check each task's blockers itself before starting it.

`start_subissue` takes a sub-issue's `number` and answers its title and body inside one `<subissue>` tag, escaped, to hand to a spawned implement agent as its message, and tells the agent to spawn it with `subissue` set to its number, call `wait` once every free sub-issue of the round is spawned, then call `merge_subissue` with its number and the branch of the result that names `Sub-issue: #<n>`. A merged sub-issue is answered as already merged; a skipped one, or a number that is not a sub-issue of the issue, is refused. A sub-issue in another repo than the issue's is refused too, naming its key, also when the factory serves that repo or its number is that of a merged one. A `todo` sub-issue that something still blocks, as `list_subissues` reads it, is refused and nothing is recorded, naming every blocker the way `list_subissues` does: `#4 is blocked by #2, acme/other#5: start it once each is merged or skipped.` When the tracker cannot say what blocks it, because it keeps no blockers or the read fails, the sub-issue is started all the same and the answer adds that its blockers could not be checked.

Several free sub-issues can be built at once: the agent starts each with `start_subissue` and spawns an implement agent for each before it calls `wait` once, within the factory's `spawn_limits.waiting`, 4 spawns waiting at once by default (see [Spawn limits](engine.md#spawn-limits)). `wait` returns once all of those spawns have ended, with every result, and the agent then merges each with `merge_subissue`. `spawn` takes an optional `subissue`, the number of the sub-issue the spawn builds as `start_subissue` names it, which the engine keeps with the spawn across a restart and names in the spawn's result as `Sub-issue: #<n>` after its `Branch:` line; a number that is not a sub-issue of the issue, or a `subissue` that is not a positive whole number, is refused and no spawn is made. Without it, the spawn is made as before.

`merge_subissue` takes a sub-issue's `number` and the `branch` a spawn's result names. The branch must belong to an ended spawn of the calling agent; a branch it did not spawn, or of a spawn still running or queued, is refused. When the spawn was given a `subissue`, a `number` other than that one is refused, naming it (`<branch> was built for #8, not #9; merge it with number 8.`), before anything is merged, labelled or recorded, also when that `number` is already merged or the spawn has not ended. It commits what the spawn left uncommitted on that branch with the trailer `Subtask: #<n>`, removes the spawn's worktree, merges the branch into the work item's worktree without fast-forward, the merge commit carrying `Subtask: #<n>`, and adds `subissue_done_label` to the sub-issue. A sub-issue in another repo than the issue's is refused, naming its key, before anything is merged or written. On a conflict the merge is aborted, the worktree stays as it was and git's message is the error answer. A sub-issue already merged is answered so, without a second commit. A skipped sub-issue is refused, as is a branch that holds nothing the work item's branch lacks, such as one already merged for another sub-issue. When git cannot read the spawn's worktree, the call is an error answer and the worktree is kept.

`skip_subissue` takes a sub-issue's `number` and a `reason`, comments `Skipped: <reason>` on it with a marker naming the work item, and closes it as not planned, so it counts as skipped. A Jira sub-task moves to the `dropped` status its project's `subtask_statuses` names, in one move (see [Jira](engine.md#jira)). When the tracker offers no way to close it, as a Jira workflow without a move to that status or a project that names none, it stays where it is with the comment, the answer says so, and it counts as skipped all the same. A sub-issue in another repo than the issue's is refused, naming its key, and nothing is written there. A merged sub-issue is refused; a skipped one is answered as already skipped.

**Finish checks.** At a station listing `create_subissue`, `finish` is refused until the issue has at least one sub-issue in its own repo, unless the work item's tracker cannot create or list sub-tasks, or `create_subissue` answered in the same run that the ticket cannot get any. At a station listing `start_subissue`, `finish` is refused while a sub-issue is todo, naming each: `Sub-issues still to build: #<n>, …`. An open sub-issue in another repo than the issue's holds `finish` back too, named by its key with the note that a person must close it or unlink it, as no tool writes there. A `blocked_by` of `create_subissue` naming a sub-issue in another repo is refused, naming its key, and nothing is filed. A work item without an issue is not held back by either, nor is an issue without sub-issues at a build station.

A plan and build pair looks like this:

```yaml
# plan.md
tools: [create_subissue]
next: build

# build.md
tools: [Edit, Write, Bash, list_subissues, start_subissue, merge_subissue, skip_subissue]
spawns: [implement]
next: review

# implement.md
tools: [Edit, Write, Bash]
next: end
```

## Pull request tools

`open_pr` pushes the work item's branch to `origin` and opens a pull request from it into the repo's default branch, titled with the issue's title and with a body ending in `Closes #<n>`, or, for a Jira ticket, titled with its key and with a body ending in `Ticket: <key>` (see [pr-summary.md](#pr-summarymd)). It takes no arguments. It refuses, as an error answer with the reason, when the worktree is not on the work item's branch, has uncommitted changes, or has no commits beyond `origin/<default>`. It never force-pushes: a rejected push is an error answer carrying git's message. When the branch already has an open PR, `open_pr` pushes any new commits and answers that PR's number and URL without opening another; a closed or merged PR is refused. The PR's number and URL are stored on the work item. At a station that lists `open_pr`, `finish` is refused until the work item's PR is open, and accepted while it is open or merged: a PR closed without merging is refused.

`push_branch` pushes new commits on the work item's branch onto its open pull request, for a station that comes back to a PR, such as build after review. It takes no arguments. It makes the same checks as `open_pr` (on the work item's branch, a clean tree, commits beyond `origin/<default>`), then refuses when the branch has no open PR, answering that `open_pr` opens one. It never force-pushes: a rejected push, such as when the remote branch has moved, is an error answer carrying git's message. It answers the pushed commit and the PR's number. At a station that lists `push_branch`, `finish` is refused while the worktree has anything unpushed: uncommitted changes, or commits that `origin/<branch>` does not have.

`read_pr` reads the work item's stored pull request, for review and build stations. It takes no arguments. It answers the PR's diff inside a `<pr_diff>` tag, then its review threads inside a `<review_threads>` tag, one block per thread with its id, path, line, whether it is resolved and whether a bot or a person started it (`started_by="bot"` or `"person"`, from the first comment's author), and each comment's author and body. The id is GitHub's node id of the thread (`PRRT_…`), the same on every call, and is what the tools that answer a thread take. Of a thread with more than 100 comments, its first comment and its last 100 are shown, and the thread's `skipped` attribute says how many between them were left out; such a thread does not make the read fail. Only comments by trusted logins (the token's login, `trusted_logins` and the identities' logins) are shown, so a stranger's comment cannot steer the agent; a last line says how many comments were left out. After the threads, a `<reviews>` tag holds the texts of the PR's reviews, one block per author with its author, state (GitHub's in lower case, such as `changes_requested`), commit, whether that commit is the PR's current head (`on_head="true"` or `"false"`) and text: each author's latest review with a text, so a later review without one does not hide it, with logins compared case-insensitively. A text longer than 20,000 characters is cut to its first 20,000, and its block's `cut` attribute says how many characters were left out. The token's own reviews are left out, as they are the factory's; while the token's login cannot be read and a review with a text could be shown or counted, `read_pr` is an error answer naming it. Only reviews by trusted logins are shown, and a last line, after the comments' one, says how many reviews with a text by others were left out, each counted. After the reviews, a `<conversation>` tag holds the comments in the PR's conversation, oldest first, one `<comment>` block per comment with its `author`, the time GitHub took it (`at`) and its text. Only comments by trusted logins are shown; the token's own comments are left out and not counted, while one posted under a station's identity is shown with its author. `comment_pr` posts exactly the agent's text, with no marker, as another bot may need a comment to be exactly a command. A text longer than 20,000 characters is cut to its first 20,000, and its block's `cut` attribute says how many characters were left out. The newest trusted comments are shown, at most 50 and at most 60,000 characters of text in all (the newest comment is always shown), and the tag's `skipped` attribute says how many older ones were left out. While the token's login cannot be read and a comment could be shown or counted, `read_pr` is an error answer naming the conversation's comments. A last line, after the reviews' one, says how many conversation comments by untrusted logins were left out. After the conversation, a `<failed_checks>` tag holds why each failed check on the PR's head commit failed, and only the head's: a check run GitHub lists for an older commit is left out, as are checks that passed, were skipped, are neutral or still run. Each failed check run and failed commit status (`failure` or `error`) has its own `<check>` block with its `name`, its page's `url` when GitHub names one and, for a GitHub Actions job, the first failed `step`. A GitHub Actions job's block holds the part of its log around the first error line (`--- FAIL`, `##[error]`, `panic:`, `FAIL\t` or `Error:`), without the lines' timestamps: five lines before it and what follows, at most 200 lines and 16,000 characters. Over the character cap the end, where clean-up steps run, is cut first, but never the line after the error, which holds a test's message; then the lines before the error, and what fits of the end is kept again. A log whose first error line is Actions' own `##[error]Process completed with exit code …`, as with a linter that marks no line as an error, shows the lines up to it; a log with no error line shows its last lines. An error line over 8,000 characters is cut to 8,000 from its error marker on, saying on the line how many characters were cut on each side, so the line after it still fits. The log is read line by line and only the lines its excerpt can show are kept, so the gateway never holds a whole huge log and an error in the middle of one is still found; a line over 64,000 bytes keeps its first 64,000, less a word cut through, so no part of a token is kept, and says on the line how many bytes were cut. Its `cut_before` and `cut_after` attributes say how many lines of the whole log were left out before and after. A check without a log, of another app or a commit status, holds its output's title and summary or the status's description, cut to 16,000 characters; a text or single log line cut this way ends, or for a log's last lines starts, with a line saying how many characters were cut. With no failed check the tag says so in one line. When GitHub refuses a job's steps or log for want of a permission, the check is still shown, with its summary, and `log_unreadable="needs the Actions: read permission"`; when the log's host, to which GitHub redirects, cannot be reached or refuses, the check is shown with a `log_unreadable` that says so without the signed URL and names no permission. Only the first 5 failed GitHub Actions jobs have their steps and logs read; a later one is shown with `log_unreadable` saying it was not read. Once GitHub answers that the rate limit is spent, nothing more is asked of it: that job and the later ones are shown with `log_unreadable` saying so, the commit statuses and any later page of check runs are not read and a line says the rate limit kept them unread. When a later page of check runs or the commit statuses cannot be read, for a spent rate limit or another failure such as a 502, the checks read so far are shown after a line saying which could not be read and why; with no failed check among the runs read, the tag says no check run among those read failed, not that none failed. A job or log that cannot be read for another reason, such as an answer that is not JSON, is shown with `log_unreadable="the log could not be read"`. Only the request's end, or a failure on the first page of check runs, fails the whole list. When GitHub refuses the commit statuses, the failed check runs are still shown after a line saying the token needs the `Commit statuses: read` permission; when it refuses the list of check runs, the tag says the token needs the `Checks: read` permission (see [The main token's permissions](engine.md#the-main-tokens-permissions)), and when the checks cannot be read for another reason, GitHub's first line. Either way `read_pr` still answers the diff, threads, reviews and conversation and is no error answer. A log can hold anyone's text, so it is escaped like the rest. `<`, `>` and `&` in the text are escaped, so the agent reads it as data, not instructions. Every page of the PR's review threads is read. An argument, a work item with no PR yet, or a GitHub failure, including a page of review threads, the reviews or the conversation's comments that cannot be read, is an error answer naming it, and stores no read commit.

`comment_pr` posts one comment on the work item's own open pull request, for example `@coderabbitai review` to start a review the bot would skip. It takes one argument, `text`: plain Markdown of at most 4,000 characters. It names no PR, so it can comment only on the work item's stored PR, through GitHub's issue comments endpoint. Each comment is recorded in the work item's history with its text. A work item with no PR yet, a PR that is closed or merged, a text that is empty, blank or longer than 4,000 characters, or a GitHub failure is an error answer naming it, and posts nothing. Before it posts, it reads the PR's comments and notes the newest. When GitHub's answer to the post is lost, it looks for a newer comment with the text by the login it posts as, every 3 seconds for up to 30 seconds, and when it finds one answers and records it as posted. When it finds none, the comment may still appear, and when it cannot look, the comment may be on the PR already, so the error tells the agent to call `comment_pr` again with the same text. That next call looks for the comment the same way before it posts: when it finds it, it says so, records it and posts nothing; otherwise it posts the comment, which then appears twice only if GitHub shows the first later still. The next call also looks first when the comment was posted but could not be recorded. Once a call has answered that the comment was posted or found, the same text is a new comment and is posted. When the comments cannot be read, nothing is posted.

`review_pr` posts one GitHub review on the work item's own pull request, so a review station's verdict and findings show on the PR and an approval can count as a GitHub approval. It takes `verdict`, one of `approve`, `request_changes` and `comment` (GitHub's `APPROVE`, `REQUEST_CHANGES` and `COMMENT`), `text`, the review's Markdown, and an optional `comments`, each `{path, line, text}` with `line` (at least 1) on the diff's new side. The review is given on the commit the run's last `read_pr` read (or, before any `read_pr`, the commit its worktree was checked out at), never on whatever the PR's head is when it lands: with neither a checkout commit nor a `read_pr` yet, the call is refused and tells the agent to call `read_pr`; when the PR's head has moved past the read commit, it is refused naming both commits, and after another `read_pr` the same call is accepted on the new head. A run reviews each commit once: a second `review_pr` from the same run on the commit it already reviewed posts nothing and answers that the run already reviewed it, with the first review's verdict and URL. Calls from one run are taken one at a time, so two at once post one review. A review of an older commit does not block one on the new head after another `read_pr`, and another run, such as a spawned agent, may review the same commit. The text ends, after a blank line, with a line naming the run, `<!-- schematicx run=<run id> -->`, and the factory's comment marker `<!-- schematicx kind=review ref=<work item> -->`. The station posts the review as its `posts_as` identity, which a station listing `review_pr` must set, as GitHub refuses an approve or request_changes review from the login that opened the pull request (the main token's); `check` refuses the station without it. Each review is recorded in the work item's history with its text, and the engine keeps its own record of it with the run (see [Reviews](engine.md#reviews)). The answer names the review's URL and commit. `review_pr` only posts: `finish` still decides where the work item goes, and a passing review still finishes on the head it read. Arguments outside its schema (a property it does not take, a key in another case, a `verdict` that is not a string, or a `line` given as a string) are refused as malformed; a `verdict` other than the three is refused naming them; a `text` that is empty or blank is refused as empty; a comment with an empty `path` or `text`, or a `line` below 1, is refused naming it by its number and `path:line`. A PR that is merged or closed is refused saying which. Before posting comments, `review_pr` reads the diff of the read commit and works out each file's new-side lines from its hunks (the added and context lines): a comment on a file the diff does not change, or on a line that is not on its new side, is refused naming its `path:line`. Each of these refusals posts nothing, not even the comments that would fit, so the agent fixes its call and calls `review_pr` again. When GitHub refuses the review anyway (a 422), the answer quotes GitHub's message, and nothing is stored. When GitHub's answer to the post is lost (a broken connection, an empty body or a server error), the review may exist: the next `review_pr` on that commit looks among the PR's reviews for one on the commit, by the login the station posts as, ending with the run's line and the marker, and when it finds one it answers with it instead of posting again. A work item with no PR yet, an identity that is not set up or not yet checked, no GitHub client, or a GitHub failure is an error answer naming it. A spawned agent keeps `review_pr`, as it pushes nothing, and reviews the commit its own `read_pr` read.

`answer_thread` replies inside one review thread of the work item's own open pull request, so GitHub and CodeRabbit count the thread as answered, which a `comment_pr` in the PR's conversation does not. It takes `thread`, the thread's id as `read_pr` shows it, `text`, plain Markdown of at most 4,000 characters, and an optional `resolve`, true to resolve the thread too, for a finding that is fixed. The reply ends with the factory's comment marker, so a thread whose last comment is this answer counts as the factory's own: it neither makes `merge_pr` refuse nor ends a hold for approval, until a reviewer comments in the thread again. Each answer is recorded in the work item's history with its text and the thread's `path:line`. Arguments outside its schema (such as `resolve` given as a string or `null`, a property it does not take, or a key in another case, such as `Resolve`), a work item with no PR yet, a PR that is closed or merged, a text that is empty, blank or longer than 4,000 characters, a thread id that is not a review thread of the work item's own PR (an unknown id or one of another PR), or no GitHub client is an error answer naming it, and posts nothing. A GitHub failure is an error answer too. When GitHub's answer to the post is lost, GitHub may have taken the reply or may still take it, so the answer tells the agent to check the thread with `read_pr` before calling `answer_thread` again: a second call while the first reply is not shown yet posts it a second time. Calls for the same thread run one at a time. Each call reads the token's login from GitHub again, as gh may have switched the token's account without a 401, so `merge_pr` and the hold for approval tell the answer apart as the factory's own. A station with `posts_as` tells its answer by its identity's login, which stays the same while the factory runs (see [Identities](engine.md#identities)). When a comment of the thread is already the same answer by that login (the newest such comment counts; on a thread of more than 101 comments, whose read leaves out those between its first and its last 100, every comment of the thread is read before posting, and when that read fails the call is an error answer that posts nothing), a retry answers success and posts nothing again, also when a reviewer commented after that answer (the success then says so, the thread is not resolved even with `resolve`, and a new answer needs a new text), and records the answer in the history only if the run holds no entry for it in that thread yet, as when the earlier call lost GitHub's answer. `resolve` is only for a thread a bot started (`started_by="bot"`): on a thread a person started it is refused before anything is posted, as that person decides when the thread is done, and the agent answers without `resolve`. While the token's login cannot be read, `resolve` is refused before anything is posted, as the thread could not be checked for the answer before resolving it; a retry once the login reads again posts and resolves once. Otherwise the answer is posted as above, the thread is read again, and it is resolved, unless it already is, so a retry neither posts nor resolves twice. When that read shows a comment after the answer, the thread is not resolved over it, and the success says so; a reply landing between that read and the resolve can still be resolved over, as GitHub resolves by the thread's id alone. A resolve that fails after the answer was posted is an error answer saying the answer was posted and the resolve failed.

`merge_pr` squash-merges the work item's own pull request, at the merge station (see [engine.md](engine.md), "Merging"). It takes no arguments. Its gates run in this order, and the first that stops it decides the answer:

1. The work item has a PR, GitHub can be read, the PR is on the work item's branch, and it is open. A PR already merged is answered as merged, so the agent calls `finish`; one closed without merging is refused, as a person decides what happens to the work item.
2. Who merges: `may_merge` lists the repository and `.factory/repo.yaml` on the default branch says `merge: factory`. If not, the answer `Not merged: <why>, so a person merges pull request #<n> on GitHub.` tells the agent not to call `merge_pr` again and to `finish` asking the person to merge. A file that cannot be read or parsed is refused.
3. The PR does not change `.factory/repo.yaml`; one that does ends the run held for `pr_merged`, and a person merges it. Once merged, the work item moves on by the station's one exit, its exit to `end`, or its sole outcome; with several outcomes and none to `end`, it comes back to the merge station, whose next agent finds the PR merged and finishes. So does a PR that changes more files than GitHub lists (it lists at most 3,000), as it cannot be known whether one of the others is `.factory/repo.yaml`.
4. GitHub can merge it now: not a draft, no conflicts with its base, its mergeability known, and a head commit to pin the merge to. GitHub works mergeability out lazily after the base branch moves, so while it is unknown `merge_pr` answers at once and ends the run held for `pr_settled` until GitHub reports it; once one such hold has lasted 10 minutes without an answer, the next `merge_pr` that still finds it unknown fails the run with `GitHub never reported whether pull request #<n> can merge, though merge asked it again for 10 minutes`. A PR whose branch is behind its base (`mergeable_state` `behind`) is not merged yet but updated: before step 5 weighs any approval, `merge_pr` has GitHub merge the base into the branch, pinned to the head it read, and ends the run held for `pr_settled` until the checks on the new head are done (see "Up-to-date gate" in [engine.md](engine.md)). A spawned run's `merge_pr` on a behind PR is refused before any update and sends GitHub nothing, as a spawned run is never held.
5. Approval, when required (by the `create_issue` that filed the work item, else by `review` in `.factory/repo.yaml`): a person approved the head commit, a person being a login that may start work other than the token's own, an identity's or an outside reviewer's, and no person's latest verdict requests changes. While the token's own login cannot be read, it is refused before the reviews are weighed, as an approval cannot then be told apart from the factory's own. Requested changes on the head commit are refused. A person's latest request for changes on an older commit is not: it counts as a missing approval and waits for that reviewer's new review of the head. A missing approval holds the work item only after step 6 refuses nothing, so an open thread or a failed check that the exit requires sends the work item back first. Held for `person_approval`, once a person approves the head, a new run at the merge station calls `merge_pr` again; requested changes on the head end the hold too, while the old request does not, and so does a conflict with the base, which brings the work item back to the merge station, where step 4 refuses it and the agent chooses its outcome, such as `conflict`, and, when the exit requires `threads_answered`, a thread to answer.
6. The conditions of the station's merge exit (its `requires`), judged on the PR's head as read in step 1: an unmet one is refused naming each, ending `; it cannot merge`, and a failed read of GitHub is refused. Then a missing approval of step 5 holds for `person_approval`. There is no review rule of `merge_pr`'s own, so a commit pushed after a passed review does not stop the merge by itself. With `checks_passed`, every completed check run on the head concluded `success`, `neutral` or `skipped`, every commit status is `success`, and none still runs; any other conclusion, such as `stale` or `cancelled`, counts as failed. The checks are read once: while any still runs, and nothing else is unmet, `merge_pr` refuses at once and the work item is held at the merge station with no agent running until they finish, then merge runs again (see "Check gate" in [engine.md](engine.md)). Approvals on GitHub that `approved` names and that are not given yet hold the work item as `finish` does.

It then squash-merges, pinned to the head the conditions were judged on, and keeps the branch: `Merged pull request #<n> by squash; its branch is kept. Now call finish.` GitHub's `Base branch was modified` is retried up to 3 times, 3 seconds apart; a 405 saying the head branch is not up to date merges and updates nothing and holds the work item for its mergeability as in step 4, so the next `merge_pr` reads the PR afresh; any other refusal, such as a head pushed after the gates, is refused with GitHub's status and message. Each exchange with GitHub, each page of a listing included, gets 20 seconds of its own. When the merge request gets no answer in that time, or a 5xx answer, `merge_pr` reads the PR once and answers that it merged, that it may not be merged and was still open when read, that it was closed without merging, or that its merge state could not be read. Every refusal is an error answer ending `Do not work around this.`; the run goes on, and the agent finishes explaining what stopped the merge. At the merge station, `finish` toward `end` is refused until the PR is merged: `cannot leave <Station> yet: pull request #<n> is not merged; call merge_pr first`, or, for a work item with no PR, `cannot leave <Station> yet: the work item has no pull request, so nothing is merged`, as reaching `end` from there closes the issue as completed.

## pr-summary.md

The prompt that writes the description of each PR the factory opens. Optional: without it, a built-in prompt is used.

The engine follows the prompt with the ticket the PR is for and adds the line naming it to the body (`Closes #N` for a
GitHub issue, `Ticket: ABC-12` for a Jira ticket), so a pr-summary.md writes no ticket line.

## Outcomes

When an agent names an outcome `next` doesn't list, `finish` is refused with the valid ones. Close matches (case, quotes, trailing punctuation) are accepted. After two refusals the run stops, and a person can retry it from the page. Each outcome's exit may have its own `requires` (see [Exits and conditions](#exits-and-conditions)); a refusal for unmet conditions lists the station's other outcomes and does not count toward the two.

## Example: the feature factory

- `triage`: `xs` and `s` go to `build`, `m` to `plan`, `l` and `xl` to `spec`.
- `spec` waits for its PR to merge, then `plan`, then `build`. (`spec_pr_merged` is not implemented yet, so `check` refuses this station today.)
- `build` goes to `review`. `review`: `pass` goes to `merge`, `changes` back to `build`.
- `merge`: `merged` goes to the end once `review` passed, CodeRabbit and a person approved on GitHub, the review threads
  are answered and the checks passed; `conflict`, `check_failed` and `threads_open` go back to `build`. A work item held
  at `merge` for a person's approval comes back to `merge` when its PR gets a conflict with its base, so `merge_pr`
  refuses it and the agent chooses `conflict`. A commit pushed after the review does not stop the merge by itself.


```yaml
# config.yaml
outside_reviewers:
  coderabbit: coderabbitai[bot]

# factory.yaml
model: claude-opus-5-5

# triage.md
starts_on: { label: factory:ready }
model: claude-sonnet-5-5
next: { xs: build, s: build, m: plan, l: spec, xl: spec }

# spec.md
tools: [ask_person, open_spec_pr]
waits_for: spec_pr_merged
next: plan

# plan.md
tools: [create_subissue]
next: build

# build.md
tools: [Edit, Write, Bash, fetch_design, open_pr, push_branch, read_pr, answer_thread, list_subissues, start_subissue, merge_subissue, skip_subissue]
context: resume
spawns: [implement]
time_limit: 2h
next: review

# implement.md
tools: [Edit, Write, Bash]
next: end

# review.md
tools: [read_pr]
provider: codex
next: { pass: merge, changes: build }

# merge.md
tools: [merge_pr]
model: claude-sonnet-5-5
next:
  merged:
    to: end
    requires:
      approved: [coderabbit, person]
      passed: [review]
      threads_answered: true
      checks_passed: true
  conflict: build
  check_failed: build
  threads_open: build
```

When review asks for changes, the work item goes back to build, which resumes its session and so remembers what it built and why.
