# Engine

How the engine takes a work item through its factory. The station fields are in [definition.md](definition.md); where
the two differ, this file describes what the engine does.

## Running a station

Each time a work item enters a station is one visit, and each visit is one agent: one run, with its own `claude -p`
process and its own entries. A visit's agent has a number, 1, 2, … per station on the work item, so a work item sent
back to `build` a second time gets `build`'s agent 2.

A new work item's first visit starts when a working slot is free: a place on a runner that announced itself (see
[Runners and places](runner.md#runners-and-places)); the program's own runner offers `max_working` places. A visit queued by a move
waits for a slot the same way, oldest work item first, so moving on never jumps ahead of other work items' runs at
stations of equal priority; at a station with a higher `priority` it does, as the next paragraph says. A work item a
station's schedule started takes a working slot like any other, in the same order.

When a slot is free, the waiting run of the station with the highest `priority` (see
[definition.md](definition.md#priority)) starts first, compared across all factories. Every run that waits for a slot
counts: replied agents, spawners whose spawns have all ended, queued spawns and visits; a spawned run counts with its
own station's priority, not its spawner's. Equal priorities start in that order of kinds: replied agents in the order of
their replies, spawners and queued spawns in the order their runs were made, and visits oldest work item first, so a
definition without any `priority` starts runs as it always did. A running agent is never stopped to make room, and no
runner is given more runs than its places. A station with a low priority can wait long when there is always a run waiting at one
with a higher priority.

The agent works in a git worktree under `<home>/checkouts/<ref>` on the work item's branch `schematicx/<ref>-<slug>`, the
slug being the issue title in lowercase words joined by `-`, at most 30 characters. The first visit fetches origin and
makes the branch from `origin/<default branch>`; the name is then kept after a title edit. Every later visit, at any station, checks the same branch out again, so
it starts from the commits the earlier visits' agents made. The worktree is removed when the run ends; the branch
stays.

A failed run can be retried from the work item's page. The retry is the same agent again: a new run at the same station
with the same number, on the same branch.

Every agent after the work item's first is handed what the agents before it did. Its run opens with the issue entry,
then a handoff entry: `from`, the station of the latest agent that finished, `at`, when it finished, `text`, its
summary, `outcome`, when it chose one, and `earlier`, one line `<Station> (<number>): <short>` per earlier agent of the
work item in start order. The prompt holds the same as a `<handoff>` block between the issue and How to finish. Earlier
agents are every visit other than the run's own, so a retry is handed exactly what the failed run was. The first
station's first agent gets neither.

### Work items without a repo

A work item may have no repo yet, such as one a person starts by hand when the factory serves several repos. A work item
started by a GitHub issue has the issue's repo from the start, and one a schedule started has the repo of its tick.

- **The single-repo rule:** when the factory serves only one repo, a work item without one gets it before its run
  starts, so it runs in a worktree on its branch as any other.
- **Read-only runs:** otherwise its run gets a temporary folder holding a checkout of each served repo at its origin's
  default branch, as `<owner>/<repo>`, and no branch is made. Each checkout has no remote, so nothing in it reaches the
  runner's clone. The folder is removed when the run ends, also when `set_repo` gave the work item a repo first: by a
  resumed turn, which then works in a worktree, or by a restart's recovery of the run.
- **set_repo:** an agent at a station that lists `set_repo` records the repo, one of the served ones (see
  [Repo issue tools](definition.md#repo-issue-tools)). Its later stations work on a branch of that repo.
- **The refusal:** a station that writes in a working copy or works on a pull request needs a repo (see
  [What follows from the tools](definition.md#what-follows-from-the-tools)). A `finish` whose move would take a work item
  without one there, after any skips, is refused, and the work item stays at its station:
  `cannot go on to Build yet: it works in a repo and the work item has none; call set_repo first with the served repo
  it belongs to`. A `spawn` at such a station is refused the same way. The repo is read from the store at the call, so
  a `set_repo` earlier in the same run lets it through. `check` refuses a definition where a work item started by hand
  can reach or spawn at such a station, down to both spawn levels, before it leaves a station that lists `set_repo`.
- **A GitHub issue's repo stays:** `set_repo` refuses to change the repo of a work item started by a GitHub issue, as
  its issue calls and its pull request's closing line name the issue in that repo.
- **A spawned agent's repo stays:** `set_repo` refuses to change a repo the work item has while one of its spawned
  agents is not ended or has made a branch, as that agent's checkout and branch are of the repo it was spawned on.
- **A Jira ticket's repo stays:** `set_repo` refuses to change the repo of a work item started by a Jira ticket, which
  is its project's.
- **A scheduled work item's repo stays:** `set_repo` refuses to change the repo of a work item a schedule started, as
  the schedule finds its earlier work items on that repo.

## Temporary files

Each agent turn gets a temporary folder of its own, `<home>/tmp/<run id>`, readable by the engine's user only, as
`TMPDIR`, for claude and codex alike; any `TMPDIR` the engine itself has is not passed on. The folder is made empty when
the turn starts, after its worktree is in place, and removed when the turn ends, however it ends: done, failed, stopped,
past its time limit, or parked to wait. The processes still working in it are killed first, and the folder is removed
once they have exited or 5 seconds have passed, a process still running then being logged (on Linux only; on other Unix
systems only the agent's own process group is stopped). A turn whose folder cannot be made ends failed; a folder that
cannot be removed is logged and changes nothing about how the run ended. A `<home>/tmp` that is a symbolic link or no
folder is refused: the turn ends failed, and nothing it points at is killed or removed.

A waiting run (one that asked a person, or waits for the agents it spawned) loses its folder when it parks, and its
resumed turn gets a new, empty one. Nothing a continuing run needs lives there: its work is in its worktree, which is
kept, and its claude session is in claude's own home.

When the engine starts, before it starts any run, it kills the processes still working in each entry of `<home>/tmp` (on
Linux only) and removes the entry: folders a crash or kill left behind, whose turn never got to remove them. No turn
runs at that point and no waiting run keeps anything there, so nothing is kept; worktrees are not touched. An entry that
cannot be removed is logged and the start goes on; a `<home>/tmp` that is a symbolic link is logged and left alone.

Agents and station texts should write temporary files under `$TMPDIR`, not `/tmp`: only `$TMPDIR` is cleaned up.

## Reloading the definition

`start` reads the definition folder once and keeps it as the current definition, which the engine, the poller and the
API all read. Every poll pass first checks the folder's fingerprint, the path, size and modification time of every
file outside `.git`, and the path of the folder a definition path that is a link points to, and reads the folder again when it changed, so a saved edit or a `git pull` in the definition
checkout is taken up within one poll interval, without a restart.

A definition that does not read, or that `schematicx check` would refuse, is not taken: the engine logs
`definition <folder> not reloaded:` with its problems and keeps the last good definition until the folder changes
again.

A run already going keeps the station it started with. Every later start, move and trigger reads the current
definition, so a work item at a station the new definition lacks fails at its next step with `Station <name> of
factory <key> is not in the definition.`

## Providers

A provider is the agent a station runs. These rules hold for every provider, so the provider pages can say that
Schematicx never handles provider credentials:

- A provider runs only through the provider's official CLI, today `claude` and `codex`.
- Schematicx never reads, stores, refreshes or forwards that CLI's credentials. The CLI signs in and keeps its own
  credentials; Schematicx has no sign-in of its own for a provider.
- Schematicx never presents itself as another client to a provider.
- A new provider adds one page under [docs/providers/](providers/README.md), the way [claude.md](providers/claude.md)
  does, and a link to that page in [docs/providers/README.md](providers/README.md).

## Tickets and trackers

A ticket is the item a work item was admitted from, kept in a tracker: GitHub's issues or, when set up, a [Jira Cloud
site](#jira). The engine works with every ticket in one common form, and only the tracker's own code
(`internal/github`'s `IssueTracker`, `internal/jira`'s `Tracker`) talks to the tracker; an architecture test fails
when other code about tickets calls GitHub's issue API.

The common form has these fields:

- `tracker`: which tracker the ticket is in, `github` or `jira`.
- `key`: what people read, unique within the tracker: `owner/repo#12` for GitHub, `ABC-12` for Jira.
  A Jira ticket moved to another project gets a new key.
- `tracker_id`: the tracker's own id of the ticket, GitHub's issue id or Jira's, which stays the same when a Jira
  ticket gets a new key; empty when unknown.
- `url`: where a person opens the ticket.
- `title` and `text`: as the tracker gave them.
- `author`: the tracker's name of whoever opened the ticket.
- `created_at`: when the ticket was opened.
- `state`: one of the three states below.
- `labels`: the tracker's labels, which carry the start signals; a stored ticket keeps none.

A ticket is in one of three states: `to_do` (nobody works on it yet), `in_progress` (a factory works on it) and
`done` (its work has ended, completed or not planned). GitHub shows to do as an open issue and done as a closed one;
it has no state for in progress, which an open issue shows by its station label alone.

A tracker does these operations:

- **Started**: list a repo's tickets that are not done and carry a start signal, such as GitHub's `factory:<key>`
  label.
- **Read**: read one ticket as the tracker has it now.
- **StartedBy**: name, per start signal of a ticket, whoever last gave it.
- **SetState**: set a ticket's state on each move of its work item, showing the move the tracker's own way: GitHub
  moves the station label, takes the trigger label off, and closes or reopens the issue; Jira moves the ticket to the
  status its project's `statuses` names for the station its work item arrives at ([Jira](#jira)).
- **Newest**: name the newest ticket before a sub-task is created, so that one whose creation's answer was lost is
  looked for only among those created since.
- **CreateSubTask** and **SubTasks**: create a sub-task of a ticket, marked blocked by other sub-tasks, and list a
  ticket's sub-tasks in the tracker's order.
- **Comment**: post a comment on a ticket, such as the link to a Jira ticket's PR.
- **AddLabel**: put a label on a ticket, such as a merged sub-task's done label.
- **List**: list a repo's tickets by state (not done, done or any) and label, newest first, as the agent tool
  `list_issues` does.

An operation the tracker cannot do answers `ErrUnsupported`, and the work goes on without it: a state the tracker
cannot show is not set and not logged, and a tool that needs the operation tells the agent the tracker does not
support it. Text the engine hands a tracker, such as a comment or a sub-task's text, is Markdown, which the tracker
converts to its own format; GitHub shows it as it is.

Sub-tasks count only in the ticket's own repo, where a number names exactly one; a sub-task in another repo is refused
by every tool and named by `finish` while it is open (#680 brings them back, with full keys).

The agent picks a sub-task by its number: the one after `#` of a GitHub key (`owner/repo#13`) or after `-` of a Jira
key (`ABC-13`). A work item whose ticket key has neither form gets a refusal from every sub-issue tool saying its
tracker's keys don't name sub-tasks by number.

A merged sub-task gets the factory's done label; on a tracker without labels, such as Jira, it is set done as completed
instead. A Jira sub-task moves only to the statuses its project's `subtask_statuses` names ([Jira](#jira)): `done` when
its part is merged, `dropped` when it is skipped, each in one move; without the name it stays where it is, and one in
Jira's done category is never moved. When the workflow offers no move to the named status, it stays where it is and
the agent is told that it is still open in the tracker, naming the status wanted and the ones offered.
`skip_subissue` comments the reason, then sets the sub-task done as not planned. When the tracker cannot set states
(`ErrUnsupported`), the workflow offers no move to the status (`ErrNoFittingMove`), or a Jira project names no
`dropped` status, the skip is still recorded, with `left_open` in its `subissue` entry, and answered as skipped but
still open in the tracker: `list_subissues` shows it `[skipped]` and `finish` no longer waits for it, in this run and
the work item's later ones. Any other failure to close refuses the skip and records nothing, so it can be tried again.
A Jira sub-task's progress is the factory's own record: one with a `merged` or `skipped` entry counts as merged or
skipped whatever Jira shows, so an open sub-task in Jira never holds `finish` back or shows wrong on the page.
When the merged work item ends, a sub-task a run recorded skipped that is still open is set done as not planned, the
other open ones as completed. When the store cannot be read for what was skipped, that is logged and all of them are
set done as completed.

Apart from a Jira ticket's PR comments ([Jira](#jira)), the engine keeps no record of the comments it posted. Each
skip of a sub-issue posts its reason and then closes the sub-issue, so a skip after a person reopened it posts its
reason again, even the same one, and a skip tried again after the closing failed posts it again too: a double comment
is better than a lost one.

A listing such as Started or List may miss a very recent change, so a ticket left out of one is looked for again in the next.

A work item a station's schedule started has no ticket: no ticket is read, no state set and nothing commented.

Pull requests, reviews, checks and merging are not about tickets and stay on GitHub, whatever the tracker.

### Jira

Tickets can also come from a Jira Cloud site. The home's `config.yaml` names the site, the projects polled and the
repo each project's work is done in, and the accounts whose labels start work:

```yaml
# config.yaml
jira:
  site: https://example.atlassian.net
  token_env: JIRA_AUTHORIZATION
  projects:
    - key: ABC
      repo: acme/widgets
  trusted_account_ids: [<account-id>]
```

- `site` (required) is the site's `https` address, without a path, query, fragment or user; `http` is taken only for
  a loopback host. A trailing `/` is dropped. The gateway's `gateway.yaml` must name the same site: it refuses a read
  of another one, and the client shows that as a problem. A home remembers its Jira tickets by key and id, not by site,
  so that a renamed site starts none of them again; use a new home for a different site.
- `token_env` names the variable holding the Jira access, which only the gateway reads
  ([gateway.md](gateway.md#jira)); `JIRA_AUTHORIZATION` when left out. It may not start with `SCHEMATICX_`, and no
  MCP server may name it in its `env` or `token_env`. Nor may it be a variable a GitHub token is read from
  (`GITHUB_TOKEN`, `GH_TOKEN`, their `_ENTERPRISE_` forms or an identity's `token_env`). Under `schematicx start` the
  variable is taken out of the environment of every agent, like every identity's and MCP server's access. Under
  `schematicx engine start` the gateway's `gateway.yaml` names the variable instead. Give both the same name: this one
  is named in the client when Jira refuses the access. `schematicx runner start` reads no settings and hides only
  `JIRA_AUTHORIZATION` from its agents, so keep a variable of another name out of the runner's environment.
- `projects` (at least one) are the projects polled, each with its `key`, such as `ABC` (a capital letter, then
  capitals, digits or `_`), and the `repo`, as `owner/repo`, that `repos` must list. A project is listed once. Its
  optional `statuses` maps station keys to the name of a status as Jira shows it, such as
  `{ build: In Progress, review: In Review, end: Ready for QA }`; an empty name is refused. Without `statuses` no
  ticket of the project is moved. Its optional `subtask_statuses` names the status a sub-task moves to when its part is
  merged (`done`) and when it is skipped (`dropped`), such as `{ done: Done, dropped: Won't Do }`; another key and an
  empty name are refused. A sub-task whose status is not named stays where it is.
  A station key in `statuses` that no factory has is refused at start and by `schematicx check`, and a reload or an
  edit that leaves one without its station is not taken.
- `trusted_account_ids` are the Jira accountIds whose labels start work; none when left out.

A ticket starts work the way a GitHub issue does, with two labels: `factory:<key>` names the factory, and the
`starts_on.label` of one of its stations names where the work starts. With the `minimal` example, whose station has
`starts_on: { label: ready }`, a ticket starts once it has both `factory:minimal` and `ready`. The ticket of a listed
project, not in Jira's done status category, becomes a work item of its project's repo. Both labels must have been
added by a trusted account, as the ticket's history names who last added each; a label the ticket was created with
counts as added by its creator. A label added by the account of the gateway's access never counts, as that is the
factory's own. Until the gateway has read that account, Jira is not polled. A ticket that moves to another project
keeps its one work item. Before a ticket starts it is read again: one that by then is done or has another key is left
to a later poll.

The engine polls Jira as it polls GitHub, about once a minute. Jira's search may not yet show a label just added, so a
ticket can start one round later, about two minutes after it was labelled. When Jira answers 429, no request is sent
until its `Retry-After` has passed; a wait of more than a few seconds shows in the client. A project whose search Jira
rejects shows there too, while the other projects are still polled.

The engine writes two things to a Jira ticket, through the gateway ([gateway.md](gateway.md#jira)):

- **Its status.** Each time its work item arrives at a station, when it is admitted and also when it comes back, as
  from review to build, the ticket moves to the status its project's `statuses` names for that station's key. A station
  the map leaves out moves nothing, and a project without `statuses` moves no ticket, while the PR's link is still
  commented. `end` counts only once the work item has ended and its PR is merged, with or without a merge station;
  a work item that reaches end without a merged PR does not move its ticket there. The PR is read when the work item
  ends (`closeOutOnEnd`) and after that in the poll rounds until it is merged (`MirrorPullRequestsOnTickets`): every five minutes while it is open or cannot be read, and
  every hour once it is closed without a merge, since it can be reopened. Each move takes the transition the ticket's
  workflow offers from where it is to a status of that name (in any case) that asks for no field; when Jira refuses it
  with a 400, the next such one. A ticket already in that status is left, and one in Jira's done category, as where a
  person moved it, is never moved out of it. When the workflow offers no such move, only one that asks for a field, or
  none that Jira takes, that is logged once as a warning naming the ticket, the status wanted and the statuses offered;
  the write is given up, the ticket stays where it is and the work item goes on.
- **One comment per PR**, with the PR's link, written in Markdown and converted to Jira's format. A stored PR whose
  comment was never kept, as after a stop between the two, has it kept at the next poll round, to be sent like any other
  write. Every PR stored for a work item counts, also one another PR replaced. A PR the engine never stored, because
  GitHub's answer to its creation was lost, and that was merged before the next `open_pr` gets no comment and does not
  move the ticket.

The move for the station a work item is admitted at is stored together with the work item, so a stop right after the
admission does not lose it.

The admission, `open_pr` or merge that makes a write only keeps it in the store and goes on, without waiting for Jira. A
loop of its own, beside the polls, looks for pending writes every poll interval and sends those that are due one after
another. A write made during such a round waits for the next one, which starts only when the round is over, so a slow
round can delay it beyond the poll interval. A write Jira did not take, such as one failing on a network error or for
want of a permission, is logged and stays pending. Up to its fifth failure it is tried again at the loop's next round.
After the fifth it waits two minutes from that failure, then twice as long after each further one, up to an hour.

Only a kept write is sent. The move to a station's status is kept in the same transaction as the work item's move there,
so a stop in between does not lose it. A ticket's moves are made in order, so the move to `end`'s status waits for a pending earlier
one; a failing comment holds back no move. A comment whose answer was lost is looked for on the
ticket, among the comments of the gateway's account, before it is sent again, so it is posted once; when comments are
deleted during that look, it is looked for again at a later try instead of being sent.

A Jira ticket's parts are Jira sub-tasks: `create_subissue` creates an issue of the project's sub-task type with the
ticket as its parent, so in the ticket's project, without labels, and a Blocks link from each `blocked_by` sub-task. Its
text ends with a marker of the attempt, by which a sub-task whose answer was lost is found among the ticket's
sub-tasks created by the gateway's account, also when another one has its title by now, so that filing the task again
adds the links still missing. While Jira does not show it, filing again creates none, since it may still appear: it is
answered as maybe created until Jira shows it, or until a person adds a sub-task with the title, which is then answered
as it is. The sub-tasks are read from the ticket itself and not through Jira's search, which can miss a new
issue for a while and also finds the stories of an epic: those are no parts, and are neither built nor closed. Jira puts a
sub-task in its parent's project, whose keys number its issues uniquely, so the tools take a sub-task's number as they
do on GitHub and name it by its whole key (`ABC-13`); a sub-task in another project, such as a moved one, is refused
by its key. The
`subissue` entries of a Jira sub-task carry its `key` and `url`. Two tickets cannot get sub-tasks, and
`create_subissue` answers why, creating nothing and letting the run finish without sub-issues: one of a project without a sub-task issue type, and one that is itself
a sub-task. The gateway's account creates the sub-tasks, so a label it puts on one starts no work, as with any ticket
([Jira](#jira)); one a trusted account adds does. A sub-task moves only to its project's `subtask_statuses`, in one move
like a ticket's and never out of Jira's done category; without them no sub-task is moved. The factory's own record
of a part, not the sub-task's status, tells whether it is merged or skipped.

Labels stay as people set them: adding a label answers `ErrUnsupported`. A Jira ticket may be
private while the repo is not, so its PR is titled with the ticket's key and its body names the key (`Ticket: ABC-12`),
which the summary prompt names too, telling the agent not to name it again;
nothing the engine writes on GitHub holds the title or text of the ticket or of a sub-task, whose merge commit names its
key. Its branch is named after the key too: `open_pr`
refuses to publish one that is not, such as one an older version named after the title, and tells the agent to rename it
and stop, so that a retry pushes the new name. An agent that cannot change the repo, such as Codex in its read-only
sandbox, is told to stop with the command for a person to run in the clone. Jira's webhooks and Jira Data Center are not supported.

## Identities

Everything the factory posts on GitHub comes from the main token, unless a station's `posts_as` names an identity.
The home's `config.yaml` names each identity and where its token comes from:

```yaml
# config.yaml
identities:
  altair:
    token_env: ALTAIR_GITHUB_TOKEN
  vega:
    token_env: VEGA_GITHUB_TOKEN
```

`token_env` is the environment variable that holds the identity's token, read at each request and trimmed; an unset
or blank variable fails the request naming the variable. An identity's name may hold only letters, digits, `-`,
`_` and `.`, as the gateway's client sends it in a header. An identity gives exactly one token source: `config.yaml`
is refused naming the identity when it gives both `token_env` and `token_command`, or neither, and when
`token_command` is an empty list.

`token_command` is a program and its arguments, such as `[mint-token, polaris]` for an app installation token. The
gateway (`internal/gateway`) runs the program itself, without a shell, so `$X`, `;` and quotes reach it as plain text.
Its standard output, trimmed, is the token; empty output fails the request. The token is kept for 50 minutes, as an
installation token lasts an hour, and the program runs again for the first request after that. When GitHub answers
401, the kept token that request sent is dropped, the program runs again and the request is sent once more; a second
401 fails the request, and a late 401 for an older token keeps a newer one. A failed run fails the request naming the
program and its exit status, never its output, as either stream may hold a token.

An identity's account doesn't change while the factory runs: the first login read for it is its login until the
factory restarts. Before anything is sent with an identity's token other than the one its login was read with, its
first token included, the gateway reads that token's login from GitHub, and the request fails when the login cannot be
read. That read shares the request's one retry after a 401, and the request is sent with the token whose login it
read. A new token of the same login is used. A new token of another login sends nothing, for reads and posts alike,
and after a 401 too: the request fails with an error that names the identity and both logins and says that the
factory needs a restart, and the other login is not taken as the identity's.
The token never appears in a log, a history entry or an error, even when an answer from GitHub echoes it.

An agent never gets an identity's token, as the engine posts for it: every identity's `token_env` variable is taken
out of the environment of each claude and codex the engine starts, at every station, whether it has `posts_as` or not,
and of the claude that writes a pull request's summary. The variables GitHub's tools read the main token from,
`GITHUB_TOKEN`, `GH_TOKEN`, `GITHUB_ENTERPRISE_TOKEN` and `GH_ENTERPRISE_TOKEN`, are taken out of them too: the
gateway names these variables to the runner, and they are taken out of the environment of every git the runner runs
and so of every hook of the repo, as only the gateway reaches GitHub. A token `gh` keeps in its own config file is not
hidden, as the agents run as the same user.

A station with `posts_as: altair` posts its `comment_pr` comments and `review_pr` reviews with altair's token, and `answer_thread` replies in
and resolves review threads with it too, telling its own earlier answer by altair's login. Everything else it does keeps the main token: reading the pull request and its review threads, opening, pushing
and merging it, labels, issues and sub-issues. A station without `posts_as` posts with the main token. `start` refuses a definition whose
`posts_as` names an identity `config.yaml` does not have, and a reload with one keeps the last good definition; `check
--home` and a factory edit refuse it too. Under `schematicx engine start` the identities are those of the gateway's
`gateway.yaml` instead ([gateway.md](gateway.md#gatewayyaml)), for the engine, a reload and a factory edit alike; `check
--home <home> --gateway <gateway's folder>` reads them from there.

The engine tells an identity's comments, threads and reviews apart by its login, which `start` reads from GitHub as
it reads the main token's. An identity's login must differ, ignoring case, from the main login and from every other
identity's: `start` refuses one that repeats either, naming the identities and the login. It also refuses an identity
whose token GitHub answers 401, naming the identity and never the token. When GitHub cannot be reached, `start` warns
on stderr and keeps running; the check runs again after each poll until every login is known, and a repeat found then
ends the engine with the same refusal. Until the check has passed, no label starts work, no approval meets
`person_approval`, and `comment_pr`, `review_pr` and `answer_thread` refuse to post as an identity, so an agent calls them again
later; runs that post with the main token go on.

An identity is read like a trusted login but is not a person. Its comments show in `read_pr`, and a review thread
whose last comment is an identity's unmarked comment needs an answer. A label it adds starts no work and its approval
never meets `person_approval`, even when its login is also in `trusted_logins`. While an identity's login can't be
read, no label starts work and no approval meets `person_approval`, since any trusted login may be that identity's;
the login is read again at each poll, and both work again once it is. A marked comment posted as an identity is the factory's
own, like one posted with the main token, so it asks for no answer.

### Outside reviewers

Reviewers outside the factory, such as CodeRabbit, are not identities: the factory posts nothing as them. They approve
on GitHub, and `outside_reviewers` in `config.yaml` names each by its login so an exit's `requires.approved` may name it
(see [Outside reviewers and the person](definition.md#outside-reviewers-and-the-person)). How their approvals are read
is in [Exits and conditions](#exits-and-conditions).

## Calls that need a GitHub key

Every call that reaches GitHub needs a key, and only the gateway (`internal/gateway`) holds one: it reads the main
token and each identity's, runs `token_command` and reads the logins. The engine (`internal/engine`) makes its calls
only through these interfaces, which `cmd/schematicx` fills in with a `gateway.Client` of the gateway it starts, naming
an identity with `As` and never sending a token. The client puts each call as a job on the engine's board of gateway
jobs (`internal/gatewayjobs`), which the gateway takes from the engine's server and answers (`Server.Pull`); the engine
never calls the gateway over the network, and `Server.Client` can only be made over such a board:

- `Pulls` (`internal/engine/pr.go`): pull requests, reviews, checks, merging, files and the default branch, with the main
  token. `*gateway.Client` is one, and so is `*github.Client`, which the gateway calls GitHub with.
- `Poster` and `Identity` (`internal/engine/pr.go`): comments, replies and reviews posted as an identity, and its login.
  `*gateway.Client`, named with `As`, is one.
- `TicketTracker` (`internal/engine/issues.go`), with `Labeler` and `Trust`: tickets, their states, sub-issues, comments
  and labels. `github.IssueTracker` (`internal/github/tracker.go`) and `*github.Trust` (`internal/github/trust.go`)
  are the GitHub ones.
- `Remote` (`internal/engine/push.go`): the gateway (`internal/gateway`). It grants, renews and ends runs, answering a
  grant or renewal with the key the run hands commits over with, which the engine keeps in memory while the run goes
  on, pushes a commit a run handed over to it to GitHub as the work item's branch and reads the branch GitHub's HEAD
  points at. It names the repo by owner/repo, spelled as the config spells it. `*gateway.Client`, sending through the
  board of gateway jobs, is the one; so is the MCP tool check of the run's grant (`Client.AllowsTool`).

### The main token's permissions

`read_pr` shows why each failed check on the PR's head failed (see [read_pr](definition.md)), which needs more of the
main token than reading the PR. On a fine-grained token or a GitHub App, `Checks: read` lists the check runs,
`Commit statuses: read` the commit statuses, and `Actions: read` reads a GitHub Actions job's steps and log; a classic
token needs `repo`. Without `Checks: read`, `read_pr` still answers the diff, threads and reviews and says the checks
need it; without `Commit statuses: read`, the failed check runs are still shown with a line saying the statuses need
it; without `Actions: read`, each failed Actions check is still shown, with a line saying its log needs it. A job's
log is not served by `api.github.com`: GitHub answers a redirect to a signed URL on another host (such as
`*.actions.githubusercontent.com` or `*.blob.core.windows.net`), which the gateway follows without the token, so the
gateway's network must reach that host too. When it cannot, or that host answers a refusal, the check says so without
the URL and names no permission. The PR's conversation comments are read with the permission that reads the PR, as
GitHub's issue comments endpoint takes `Pull requests: read` or `Issues: read`.

### The gateway

`schematicx engine start` starts no gateway and reads no GitHub key: it serves the board of gateway jobs first and
waits for `schematicx gateway start` ([gateway.md](gateway.md)) to announce its identities, in their order, its
`may_merge` and its repos. Only then does it build the definition, the identities' clients, `Engine.MayMerge`,
`IdentityOrder` and the poller, and recover; until the announcement the app answers each request at once 503 with `Schematicx-Not-Taken`, and from it until the
recovery is done it holds them, as it holds runners' calls from the start. Its `config.yaml` may not have
`identities` or `may_merge`, which are `gateway.yaml`'s: engine start exits 2 naming `gateway.yaml` when it does. It
exits 1 when the gateway does not serve a repo of `config.yaml`, naming the repo, or an announced identity is also an
outside reviewer. `schematicx start` runs its gateway in its own program from `config.yaml`, whose announcement goes the
same way.

The gateway is the only place that holds the main token and reaches GitHub with git, through the same `gateway.Server`
that answers the engine's GitHub calls, which it takes as jobs. Under `schematicx start` its listener serves git's copies to runners and
nothing else (the listener of `schematicx gateway start` is in [gateway.md](gateway.md#what-it-passes-on-and-refuses)): a request under `/gateway/v1/`, the engine's API, is answered 403 there, with any key, and the refusal is logged. `cmd/schematicx/start.go` makes it with its copies under `<home>/gateway`, a bare copy of each repo at `<home>/gateway/<owner>/<repo>.git`, the URL of each
configured repo's place on GitHub, `https://github.com/<owner>/<repo>.git` from the repo's `github` and never from the
clone's origin (`SCHEMATICX_GITHUB_GIT_ROOT`, when set, stands in for `https://github.com`, as the end-to-end tests'
folder of bare repos does), and the main token as its key, read for each call that reaches GitHub, and serves the
copies under `/git/` on the gateway's own listener at `127.0.0.1` on a free port. A git fetch there, `info/refs?service=git-upload-pack`
and `git-upload-pack`, and a push both need a run's git key (`Copies.RunAuthorization`) and that run's grant for the
repo; the gateway's own key opens neither. The engine calls the run's tools in the run's name with jobs that carry the
gateway's own key and the run's id in `Schematicx-Run`; there is no key of a run's own for the API. The listener refuses
the gateway's key, and the API is reached only as a job, so an agent that reads its git key from its environment cannot
call GitHub's API with it. The board of gateway jobs
(`internal/gatewayjobs`) orders each run's jobs: its grant, renewals and end go out one at a time in the order asked, a
job in its name only once the grants and renewals before it are answered, and its end only once its jobs taken before
it are answered; once its end is on the board, a job in its name is refused there as not granted. Jobs of different
runs, and the engine's own, never wait for each other. The gateway carries a job out within the time its caller still
waits, and within 10 minutes when it waits without a limit, so a GitHub or origin that stops answering holds no run's
end. While it carries a job out, it asks the board (`POST jobs/{id}/wanted`, held open) whether the job's caller still
waits, and ends the job as soon as it no longer does, as when a run is stopped during a push, so a stopped run's
end does not wait for a slow GitHub or origin. When it stops taking jobs, the gateway of `schematicx start` ends the jobs
under way at once, as the engine's own calls have ended by then, and `schematicx gateway start` lets them end by
themselves first ([gateway.md](gateway.md#stopping)). It hands the answer in until the
board takes it, and when the board refuses an answer, it hands in that the job's outcome is unknown instead. A taken job
whose caller gave up stays on the board, holding the run's end, until the gateway answers it: a take sent again gives
it again with 1 ms left. A grant whose answer did not come is ended again on each pass, as a failed end
is. The engine grants a run when it starts, before its first turn, naming the work
item's repo, branch and PR, the station's tools, its `posts_as` identity and the end of its time limit, and ends the
grant on every way out of the run, also when it waits for a person; a run that resumes is granted again. A fetch or
push without a key, with a wrong one, after the run's grant ended or its time limit passed, or of another repo than the
run's is answered 403, saying which, before anything reaches GitHub, and the refusal is logged with the run. The gateway
keeps each run's grant, what the run learnt through it (the PRs it opened or found, the review threads it read, the
issues it created or listed) and its end in a file of its own under `<home>/gateway/.run-grants/`, so a gateway that
starts again goes on with them once the engine renews them: running agents' fetches and tool calls work again with no
step of their own, and an ended run stays refused. A grant read from its file at the gateway's start is used only once
the engine renews it, as the file may hold a grant whose end could not be written: the engine renews the grant of each
run going on at every pass, a tool call before that is answered as an unknown run, and a run's git fetch or push waits
up to 30 seconds for the renewal. A run's renewal and its end wait for each other, so a renewal never brings back a
grant that ended while the gateway was down. A grant is used only once it is kept in its file. An end empties the run's file, which needs
no free space and no write access to the folder, and never touches another run's. The emptied file then names the grant's time limit, when it has one, and the gateway's start removes the file once that has passed: a renewal carries the same limit, so it could not bring the run back. An end the gateway answers with an
error is sent again by the engine on each pass until the gateway keeps it, and when it starts, the engine ends every
grant the gateway holds: no run of an earlier process goes on. When that fails, it is sent again on each pass, and no
run starts until it works, so a queued run waits instead of failing at its grant. A run the gateway holds no grant and no end of, as when its file is lost, is answered
428 at git's copies and an unknown run at the API; the engine's run clients and its hand-over then renew the run's
grant and try once more, unless the run has ended. The gateway refuses the renewal of a run it saw end and keeps a
grant it holds, in one step. Only posts name the `posts_as` identity: a run's other calls that name one are refused. The runner's own fetches that no run makes, finding a work item's branch and measuring merged PRs, send the
runner's key (`Copies.RunnerAuthorization`), which fetches but never pushes. The agent's program gets its run's git key
in its git's environment, as a header for its worktree's origin alone, so a `git fetch` in its worktree works while the
run lasts and no other server it fetches from gets the key. A request whose `Host` is not `localhost` or a loopback
address is answered 421 before anything is read or fetched, so a web page that points its own name at this machine
cannot read the repos. It serves the configured repos alone: a request for any other is answered 404, without
reaching GitHub, also when a copy of it is there. The key is given to the gateway's git only through its environment, as
a setting for the repo's place alone, so no other address gets it, a redirect's included; it is written into no copy's
config. Each fetch of a copy also points its `HEAD` at the branch GitHub's `HEAD` points at, so a new default branch
reaches the runners. A push's command list is read into memory up to 1 MiB; a longer one is answered 413.

The runner works in its own clone of each repo, `<home>/clones/<owner>/<repo>`, never in the configured `path`, which
the definition editor still pushes from, and its worktrees are under `<home>/checkouts`. The
clone's origin is the gateway, `http://127.0.0.1:<port>/git/<owner>/<repo>.git`; the port changes with each start, so the
runner sets origin to the current address before it uses the clone. The clone's fetches prune, so a branch deleted or
renamed on GitHub is never taken for the work item's. Each time it is used it takes `user.name` and `user.email` as git gives them
in the configured clone, its own settings first and then the global ones, an `includeIf` that matches that folder
included, so commits are made as the person's clone makes them, also after they were set there for a retry, and one removed there is removed from the runner's clone too; without them, and
with none in git's global settings either, the runner's merges and the agents commit as `Schematicx <schematicx@example.com>`. `runner.Work`'s `Fetch` and `DefaultBranch`
(`gitremote.Git`'s, given by `start.go`) run `git fetch` and `git ls-remote` against that origin, with the key the
request names in an `Authorization` header given in that git's environment only. A fetch from the
gateway first brings its copy up to date from GitHub, making the copy when it is missing or was deleted, so a repo the
gateway has no copy of works on its first ticket. When GitHub refuses the key, the fetch fails with the gateway's
message, which names the repo, and so does the run's failure on the work item; when GitHub cannot be reached, the
gateway answers 503.

A push (`push_branch`, `open_pr`) goes in two steps:

1. The runner hands the commit over from the work item's worktree. It first reads where the run's ref is on the
   gateway with a keyed `git push --dry-run`, then runs the repo's `pre-push` hook (`git hook run pre-push`, with the
   arguments and input `git push` gives it: the run ref's present commit, or no line when the ref is already at the
   commit, as on a retry), once per push, on the runner, with neither the GitHub key nor the run's key in its
   environment, so a hook that needs a key does not work. When the hook passes, it runs
   `git push --no-verify origin +<commit>:refs/runs/<run id>/<branch>` with the run's key (`Copies.RunAuthorization`)
   in an `Authorization` header given in that git's environment only. The run's own ref may be moved to any commit, so
   a commit rebased after GitHub refused a push can be handed over in the same run; the push to GitHub is never forced. A gateway answering 503 makes the answer name the repo and say that the push can be tried
   again; one answering 502 makes it say that the key has no access to the repo, and name it. It runs when it is in the repo, named by a `core.hooksPath` inside the repo that the
   configured clone sets, which the runner's clone takes over when it is made. A hook only in the configured clone's
   `.git/hooks`, in a `core.hooksPath` of its own outside the repo, or in a folder inside the repo that git does not
   track (such as husky's generated `.husky/_`, which a fresh checkout lacks) does not run: `start` warns about each
   such `pre-push` hook. husky v9 writes a `pre-push` stub into `.husky/_` for every repo, so the warning shows for
   such a clone also when the repo has no `.husky/pre-push`. A hook named by the person's global git settings runs, as those apply to the
   runner's clone too. A failing hook's output, or the gateway's refusal, is the tool's answer, and nothing
   reaches GitHub. The gateway takes a push only to refs under the run's own `refs/runs/<run id>/`, and never a
   deletion. Fetches from the gateway do not list `refs/runs`.
2. The engine asks the gateway to push the commit, naming the run. Before it sends anything, the gateway checks that the
   branch is the work item's own (not `main`, not another work item's, not a spawn's), that the run's grant is live
   and covers the repo and the branch with `open_pr` or `push_branch`, and that the commit is the tip of a ref the same
   run handed over; then it pushes to GitHub, never forced, and runs no hook. A refusal is the tool's
   answer: not the work item's branch, a commit another run handed over, a push GitHub rejected with git's message,
   GitHub not reachable (the answer says it can be tried again), or no access to the repo (the answer names it), also
   when the GitHub key cannot be read. After a push, the gateway removes the run's ref of the commit, and the runner's
   clone records `origin/<branch>` at the commit. A ref whose push failed stays, so the push can be tried again, also
   after the gateway starts again: its start removes only the refs of runs whose grant it did not keep or whose
   time limit has passed.

`internal/engine` runs no git at all: it reaches the runs' folders and the git work between turns only as actions
([Actions](runner.md#actions)), and the agents' turns only as jobs ([Jobs and reports](runner.md#jobs-and-reports)); the
requests and answers of both are plain data, which a runner carries out with `runner.Work`. The engine's own `Repos`,
set from the config's `repos`, are the repos runs may work on.
`Work.Prepare` fetches before it makes a work item's new branch from the default branch, passing the fetch to
`worktree.Add`, and without a `Fetch` it makes no new branch. `Work.MeasureMerged` (`internal/runner/measure.go`)
fetches the default branch before it reads the squash commits of merged pull requests, and without a `Fetch` measures
with what the clone has.

Opening a pull request takes its base from `Remote`'s `DefaultBranch`. To save a factory by pull request,
`internal/factoryedit` fetches, pushes and lists origin's branches through `gitremote.Git` from the configured `path`,
and reads the default branch from GitHub.

#### Updating to the gateway

Finish or push open work before updating to the version with the gateway: the runner does not take work over from the
configured clone or from the worktrees an earlier version made under `<home>/worktrees`. An open work item goes on from
its branch on GitHub, found by the work item's ref after a fetch, also when the issue's title has changed since. The old
worktrees and the configured clone are only read, never changed or deleted: no commit, stash, fetch into them or
clean-up. When an old worktree of the work item or of its spawns has uncommitted changes or untracked files, or a branch
of the work item or of its spawns in the configured clone has commits that are on no branch on GitHub, the run fails
before an agent starts, with a message that names the folder or the branch and says to push the work first and then
retry; so does an old worktree or configured clone that git cannot read. The configured clone's branches are checked
only until the runner's clone has the work item's branch, so later local commits there are the person's own. A spawn's
branch pushed to GitHub by hand is taken from there for its merge or its next checkout. An agent's session from before
the update belongs to the old worktree's folder, so a run that resumes it may not find it.

## Reviews

Each review an agent posts with `review_pr` is kept with its run: the identity it posted as (the `posts_as` name, empty
for the main token), that identity's GitHub login, the verdict, the commit it was given on, GitHub's review id and its
URL, with the time in UTC. The engine relies on this record, not on GitHub's copy, because GitHub's copy changes
under it: a ruleset that dismisses stale approvals turns the approval into a dismissed review after the next push,
while the engine still needs to know which commit its station approved and as whom.

The record is written before the review is posted, without GitHub's id, and completed once GitHub answers. When
GitHub refuses the post (a 4xx), the record is dropped. When the answer is lost, the record stays without an id, and
the run's next `review_pr` on that commit looks for the review on GitHub before it posts again (see
[`review_pr`](definition.md)).

## Other MCP servers

A station whose `tools` name `<server>/<tool>` or `<server>/*` (see [definition.md](definition.md#mcp-server-tools))
gets those tools through the factory's MCP endpoint, which its agent already has. The engine, not the agent, holds the
servers' access.

- **Connecting.** At the start of each run, before the agent starts, the engine starts each named server's `command` or
  reaches its `url`, and lists its tools. When that fails, because the program does not start, the URL refuses the
  connection, or the server has no tool of an exact name the station gives, the run fails at its start with a reason
  that names the server, and the tool when one is missing. A station naming no server tool connects nothing.
- **Names.** The agent sees each allowed tool as `<server>__<tool>` among the factory's own tools, with the server's
  description and input schema. `claude` is allowed it as `mcp__schematicx__<server>__<tool>`. A server's name holds no
  `_` and no factory tool's name holds `__`, so the names cannot clash. The work item's page shows such a call as
  `<server>/<tool>`. A listed tool whose `mcp__schematicx__<server>__<tool>` holds anything but letters, digits, `_`
  and `-`, or is longer than 64, fails the run at its start, naming the server and the tool, cut to 40 characters, as
  the name is the server's own text: such a name could add
  another permission to `claude`'s comma-separated `--allowedTools`, also through `<server>/*`.
- **Allowed tools.** Only the tools the station names are listed, and a call of any other name is answered with an error
  result without reaching the server. `<server>/*` allows every tool the server lists.
- **Access.** The variables a server's `env` and `token_env` name are given to the server's program or sent to its URL
  by the engine, and kept out of every agent's environment, at every station, as the identities' tokens are. The proxy
  and certificate variables (`HTTPS_PROXY`, `HTTP_PROXY`, `NO_PROXY`, `ALL_PROXY` and their lower-case forms,
  `SSL_CERT_FILE`, `SSL_CERT_DIR`, `NODE_EXTRA_CA_CERTS`, `REQUESTS_CA_BUNDLE`) are not a server's access: a server
  naming one gets it, and every agent keeps it, so naming `HTTPS_PROXY` does not cut the agents off their provider.
  A server at a `url` without `token_env` that was signed in to with [`mcp connect`](#signing-in-to-a-server) gets
  that access as its bearer token, which no agent gets either.
- **Ending.** The server programs a run started are ended with the run: when it finishes, fails, is stopped or runs
  out of time.
- **Answers.** The agent gets a server's answer as text: its text blocks, each other block as its JSON, or its
  structured content as JSON as the server wrote it when there is no block. In that text, the values of the server's
  access variables (its `env` and `token_env`, without the proxy and certificate variables) of 8 characters or more are
  replaced by `[hidden]`, each as it is and as it is written inside a JSON string, the longest first, so neither the
  agent nor the run's entries get them. Shorter values, such as the profile `default`, are ordinary words in answers and
  are left as they are. Every bearer token sent to a server reached by URL, whatever its length, also one renewed during
  the call, is hidden too, in the answer and in what the server said in an error. A tool list keeps the access
  variables' values, but leaves out a tool whose name holds a bearer token, which can then not be called and is no
  missing tool when the station names it exactly, and has every
  bearer token hidden in each other tool's description and input schema, its keys included; a number that holds one
  becomes the string `[hidden]`. The schema is sent on as decoded, so a duplicate member cannot keep one. Any other
  form, such as `\u0026` for `&`, base64 or a value split in two, is not hidden.
- **Turns.** A request to the run's endpoint gets the server tools of the turn whose token let it in. Once that turn
  is over, it lists none of them and a call answers an error, also when a reply has resumed the run with new tools.
- **Errors.** A call that fails, also one to a server that stopped, gives the agent an error result and the run goes
  on. The result holds the engine's error and what the server said, with the same values hidden. What a server says is
  never logged or put in a run's failure reason.

`claude` and `codex` stations work the same way here: both reach the servers only through the factory's endpoint.

## Managing MCP servers

`schematicx mcp` adds, lists, removes and signs in to the servers under `mcp_servers` in the home's `config.yaml` (see
[definition.md](definition.md#mcp-server-tools)). Each takes `--home <dir>`, by default `$SCHEMATICX_HOME`, then
`~/.schematicx`. A running engine picks up a change from its next run, without a restart: a run that has started
keeps the servers it started with.

`mcp add` has two forms, one for a server reached over HTTP and one for a program speaking MCP on its standard input
and output:

```
schematicx mcp add sentry --url https://mcp.sentry.dev/mcp --token-env SENTRY_TOKEN
schematicx mcp add aws --env AWS_PROFILE --env AWS_REGION -- uvx awslabs.aws-api-mcp-server
```

It first connects to the server, with the variables named, and lists its tools, and only then writes the entry,
printing the tool names one per line. Only the new entry's lines are added; the file's comments, blank lines and other
settings stay as they were. It is refused, and `config.yaml` left as it was, when the home has no `config.yaml`, the
name is taken or breaks the name rule, a `--env` or `--token-env` is not the name of a set variable, the entry breaks
a rule of `config.yaml`, `mcp_servers` is written in flow style (`{…}`), or the server cannot be reached or does not
list its tools. `--env` and `--token-env` take names, never values: the value of a variable is never printed, also not
when a value was given where a name belongs, and of a server that fails only the error is printed, not what it said.

The variables are read where the server is used: `mcp add` and `mcp list` connect with the shell's environment, but
a running engine's runs use the environment `start` was started with. A variable exported after `start`, such as a
new token, is unknown to that engine until it is restarted with it set. Until then a run naming a server whose
`token_env` the engine lacks fails, while a program server's `env` variable the engine lacks is left out of the
program's environment, so the program starts without it and may fall back to a default, such as a default profile.
After a successful add, `mcp add` says which of the two applies on stderr, naming the server's variables. A variable that holds a GitHub
token, the main one or an identity's, is refused before any variable is read, without saying whether it is set.

`mcp list` prints each server in name order: how it is reached, its `url` or its program and arguments, never a
variable's value; whether it answers, connecting as `mcp add` does, one server at a time, each within the same time
limit; and the stations, as `<factory>/<station>`, whose `tools` name it.

```
$ schematicx mcp list
aws: program uvx awslabs.aws-api-mcp-server
  answers: yes, 12 tools
  stations: ops/build
sentry: url https://mcp.sentry.dev/mcp
  answers: no: <the connect error>
  stations: no station
```

A server at a `url` without `token_env` also has a `sign-in:` line: `signed in` when it answers with its stored
access, and `needed; run schematicx mcp connect <server>` when it answers that it needs a sign-in, which it does
without access or when its access cannot be renewed. A server that answers without any access has no such line.

When the definition does not read, the servers are still listed, each with `stations: the definition could not be
read`, and the reason goes to stderr.

`mcp remove` takes a server out:

```
schematicx mcp remove sentry
```

Only the entry's own lines go, from its key to its last setting, with the comments inside it, inline ones too; the
comment lines above its key and after its last setting stay byte for byte. When it was the last server, `mcp_servers:` stays, empty. It is refused, and `config.yaml` left as it was, when `mcp_servers` has no such server, when a station's `tools`
name it, naming each such station, or when the definition does not read, as whether a station uses it is then not
known. Its signed-in access is deleted once the edit of `config.yaml` is known to be allowed, just before the file is
written: when the access cannot be deleted, or the edit is refused, such as for a flow-style `mcp_servers`, nothing is
removed and `mcp remove` can be run again. When only the writing of the file fails, it says that the signed-in access,
if there was one, was deleted before the write failed and the server is still in `config.yaml`, so that `mcp remove`
can be run again. A sign-in that `mcp connect` saves after that deletion is not deleted.

### Signing in to a server

Many servers at a `url` have no key to put in a variable: a person signs in to them in the browser (OAuth). `mcp
connect` does that once for a server of `mcp_servers` that has a `url` and no `token_env`:

```
$ schematicx mcp connect notes
Open this address in a browser and sign in to mcp server notes:

https://auth.example.com/authorize?client_id=…&code_challenge_method=S256&…

Waiting until 3:04PM for the browser to come back to the running engine...
mcp server notes is signed in; stations using it act as the account you signed in with
```

It follows the MCP specification's authorization: it finds the server's authorization server from the server's 401
or its `/.well-known/oauth-protected-resource`, registers a client there when it has none yet, and prints an address
that asks for a code with PKCE (S256), a random `state` and the server as `resource`. The browser is sent back to the
running engine's `/mcp-sign-in/callback`, at the `listen` address of `config.yaml`, so `start` must be running; the
engine keeps the code for the waiting `mcp connect`, which swaps it for access with the PKCE verifier only it holds.
A callback with an unknown state, one that has run out (after 10 minutes) or one already used answers 400 and keeps
nothing. `mcp connect` exits 1 when the server is not in `mcp_servers`, is reached by a program or has `token_env`,
when the sign-in runs out or is interrupted, or when the token endpoint refuses the code; it never prints a code or a
token. Plain `http` is refused for any host but loopback.

The access is kept in `<home>/mcp-access/<server>.json`, readable only by the owner in a folder only the owner opens,
never in the database, `config.yaml` or a log, and never in an environment: not an agent's, nor that of the runner's
git or the `pre-push` hook it runs. It is bound to the server's `url` at the
sign-in: when `config.yaml` gives the name another `url`, the access is sent nowhere and the server needs a sign-in
again, and `mcp remove` deletes it. From the next run on, the engine sends it to the server as its bearer token.
Running `mcp connect` again replaces it. Access that runs out, or that the server refuses, is renewed with its refresh
token, also during a run and without the agent noticing; a sign-in is needed only when the token endpoint refuses the
renewal, there is no refresh token, or the server refuses the renewed access too. Such access is given to the server no
more, also where the server would still take it, until `mcp connect` replaces it. A token endpoint that cannot be reached, or answers 5xx, fails the call as any
error does and asks for no sign-in.

`mcp add --url` without `--token-env` keeps a server that answers that it needs a sign-in, without listing its tools,
and says to run `schematicx mcp connect <server>`. `mcp connect` refuses a server whose metadata names another server
as its resource, and authorization server metadata whose `issuer` is not the authorization server it was looked up
for. It asks for the scope the server's 401 names, else every scope its resource metadata lists, and registers a new
client when `listen` changed since the last sign-in. A sign-in declined in the browser ends `mcp connect` at once with
exit 1, naming the OAuth error.

A run whose station names a tool of such a server that has no access, or whose access the server refuses and that cannot
be renewed, neither fails nor ends: before its agent starts, the run is queued again and the work item is held at its
station, waiting for `mcp_sign_in` to that server. The wait is stored, so a restarted engine keeps it. The run gets a
`sign_in_needed` event entry naming the server, and the work item's ticket, unless it is a Jira ticket, one comment:
`Waiting for a sign-in to MCP server <server>: run schematicx mcp connect <server>.` On each pass, `CheckWaits` connects
to that server alone, with no agent, and once it accepts its access ends the wait with a `signed_in` entry, so the
queued run starts by itself; a sign-in to another server leaves it waiting. A spawned run is held the same way, and its
queued spawns with it; its spawner keeps waiting and collects it once it ends. A work item waits for one server at a
time: a second agent of it that needs another server while it waits is queued again with its own `sign_in_needed` entry,
but the wait, and the one comment, stay the first server's; once that wait ends, the second agent starts again and, when
it still needs its server, is held for it, with a comment then. A spawned agent that needs a sign-in while the work item
waits for something else, such as its pull request's merge, is queued again the same way, keeps that wait, and starts
again once it ends. When the access ends during a run and cannot be renewed, the agent's call of the server's tool
answers an error naming `schematicx mcp connect <server>` and telling it to end its turn, and the run is held as above:
once signed in, the run, main-line or spawned, resumes its agent's session in the worktree it left. A turn held before
its agent starts keeps what it was resuming with, such as the person's reply or the spawns' results, and gets it once
signed in. A resumed run adds to the tokens it used before the hold.

Agents act as whoever signed in: a station's calls of the server can do whatever that account can. Sign in with an
account of the factory's own, with only the rights its stations need, rather than a person's.

## Running a codex station

A station with `provider: codex` runs OpenAI's Codex CLI instead of `claude`, read-only. There is no fallback: when
codex cannot run, the run fails and `claude` is not started. The run stores its provider, `codex`, and its model, the
station's `model` or else the factory's.

The engine runs `codex` from `PATH`, or the program the config's `codex_command` names, in the run's worktree:

```
codex exec --json --sandbox read-only --skip-git-repo-check
  -c approval_policy="never"
  -c mcp_servers.schematicx.url="http://<listen>/mcp/<token>"
  -c mcp_servers.schematicx.tool_timeout_sec=<time limit in seconds>
  -c mcp_servers.schematicx.default_tools_approval_mode="approve"
  [--model <model>] [resume <thread id>] -
```

Each `-c` value is one argument. The URL is the run's own MCP endpoint, as `claude` gets it in `--mcp-config`, with a
wildcard listen host replaced by `127.0.0.1`; nothing is written to a file. The station's `tools` are not passed: codex
gets its read-only sandbox and the factory's MCP tools. The prompt goes to codex's stdin, as it goes to claude's,
which the closing `-` names. A turn that goes on in the run's thread (the finish reminder, a
reply to `ask_person`, a spawner woken by its spawns) adds `resume <thread id>` after the flags, with its own prompt on
stdin; a run with no stored thread starts a fresh `exec` with that prompt instead. A Retry of a failed codex run is a
new run that carries the failed run's thread and resumes it with the prompt a fresh start gets; claude's retry starts a
new session.

At a codex station with `context: resume`, a visit that brings the work item back resumes the thread of the station's
latest done main-line run with `resume <thread id>`, the return prompt on stdin, and falls back to a fresh `exec` with
the full prompt when codex cannot resume the thread, as [Returning to a resume station](#returning-to-a-resume-station)
says.

codex runs on the login `codex login` made on the machine. The engine removes `OPENAI_API_KEY` from codex's
environment, so a key meant for something else is never billed, and it neither reads nor sets codex's own settings
(`~/.codex`, `CODEX_HOME`).

codex's JSONL stream becomes the run's entries:

| Line | Becomes |
|---|---|
| `thread.started` | The run's session: its `thread_id`. |
| `item.started`, an `mcp_tool_call` | At once, a tools entry named after the tool, with its arguments as for `claude`, state `ok` and `waiting` set; a `report` call is instead a report entry, `{ kind: "report", text }`, holding its progress sentence, which the chat shows as a progress line rather than a tool step. |
| `item.started`, a `command_execution` | At once, a tools entry `Bash` with the command, state `ok` and `waiting` set. |
| `item.completed`, an `mcp_tool_call` or `command_execution` | The answer of the call its `id` started: it clears `waiting`, keeps the result's text blocks as text and of each other block, such as a picture, sound or file, only its kind, as `[image]`, with its `structured_content` as JSON when it has no text, the error's message, or a command's `aggregated_output` followed by `exit code N`, and sets the state to `failed` on a `failed` status, an error or a nonzero exit code, else `ok`. It changes the stored tools entry and adds none, so the page's chat shows the call where it started. A completed call whose start never came is a tools entry of its own. |
| `item.completed`, an `agent_message` | A message entry; the last one is checked for `I stopped:` as for `claude`. |
| `turn.completed` | The turn's usage: input is `input_tokens` less `cached_input_tokens`, cache read is `cached_input_tokens`, and output is `output_tokens`. |
| `turn.failed`, `error` | The run's failure reason: the message, cut to 300 characters, or `codex reported an error`. |

Any other line is skipped. Usage is summed over the run's turns and stored with each `turn.completed`; a run whose
stream never completed a turn stores no usage.

claude's `tool_use` blocks, too, are tools entries at once, state `ok` and `waiting` set, those of one stream line
together; the `tool_result` that names one by its `tool_use_id` is its answer, as codex's `item.completed` is. The page
is sent the end state of a call once its answer came: an answer bumps the work item's seq, and the event stream sends
the answered tools entry again under that seq, with its own.

For both programs a call's input and its answer are each kept to 64 KiB: a longer one keeps its first and its last
32 KiB, cut on whole characters, with a line `[… N characters left out …]` between them, and `input_cut` or
`output_cut` is that N. A line of the stream is read up to 10 MiB; a longer one is skipped, and when its start
names the call it answers (claude's `tool_use_id`, codex's item `id`), that call is answered in its place with the
detail `answer not kept: its line was over the 10 MiB limit`, state `failed` when the start shows an error, a failed
status or a nonzero exit code, else `ok`. A call that comes without an id cannot be answered, so it is a tools entry
that is not `waiting`.

A call whose answer never comes stays stored as `waiting`, whatever ended its run: nothing cleans it up. The page and
`read_run` read from the run how to show it (`factory.Entry.ShownIn`): with the state `running` while the run's status
is `running`, and in any other status with the state `unanswered` and the detail `no answer recorded`.

A codex run fails with:

- `cannot start codex: <error>` when the program is missing or does not start;
- `codex exited with code N: <stderr>`, the last 2,000 characters of what it printed to stderr, or `no output`;
- `stopped at the time limit of <limit>`, as for `claude`, which stops codex;
- `the agent ended its turn without calling finish` when codex ends a turn without finish, after the one finish
  reminder turn, as for `claude`. The reminder resumes the turn's thread; when the stream named none, it is a fresh
  `exec` whose stdin is the turn's prompt followed by the reminder.

## finish

The agent ends its visit by calling `finish` with a summary, a short phrase and, at a station whose `next` is a map,
the outcome it chose. In one change the engine then:

- appends the run's done entry, holding the summary, the outcome (when there is one) and `next`, the station the exit
  leads to;
- ends the run done, storing the same;
- unless the exit is `end`, sets the work item at that station and queues its next agent there.

At `end` no run is queued: the work item stays at its last station and reads done from its last run.

When the run already ended before the finish was stored, at the time limit or by a restart, the finish is dropped and
the work item does not move.

### Exits and conditions

Before it moves the work item, `finish` judges the `requires` of the exit the agent chose (see
[Exits and conditions](definition.md#exits-and-conditions)); `merge_pr` judges those of the merge station's exit to
`end` the same way before it merges. An exit without `requires`, or with `requires: {}`, leaves at once. A spawned run's
finish leaves through no exit, so it judges none.

Where each condition is read from:

- `approved`, an identity: from the store, not GitHub. Its latest `approve` or `request_changes` review on the work
  item, from any of its runs and on any commit, is the verdict (see [Reviews](#reviews)); a review still being posted
  does not count. GitHub's copy is not read, so a ruleset that dismisses the approval after a push does not undo it.
- `approved`, an outside reviewer or `person`: from the PR's reviews on GitHub. An outside reviewer is its login's
  latest approving, requesting-changes or dismissed review; `person` is the latest such review of each login that may
  start work, other than the token's own and the outside reviewers'. An outside reviewer's approval of any commit
  counts; a person's counts only on the PR's head, and one of an earlier commit is missing, with a line saying the
  approval is needed again, until the PR is merged: a merge by hand is the strongest approval. A dismissed review is
  a verdict that approves nothing, so an approval GitHub dismissed counts no more. Changes requested on the head are
  refused; changes requested on an older commit count as an approval not given yet. While the token's own login
  cannot be read, `person` is not judged, as a person's approval cannot be told apart from the factory's own.
- `passed`: from the store. The named review station's latest finished review, on the main line or spawned, passed
  when it stored a reviewed head (see "Review gate" under [Merging](#merging)); one that sent the work item back stored
  none. The head it passed is not compared with the PR's head now.
- `threads_answered`: the PR's review threads on GitHub, as the `person_approval` and `github_approvals` holds read
  them: an unresolved thread whose last comment is by a trusted login other than the token's own, and is not the
  factory's own comment, is unmet, named by `path:line` and the author of its last comment. While the token's own
  login cannot be read, nothing is judged.
- `checks_passed`: the check runs and commit statuses on the PR's head, read once.

Each unmet condition is one line, and they come in three kinds:

- **Refused.** An identity not approving, a review not passed, a thread to answer, a failed check or changes
  requested on the head. When an approval by an outside reviewer or `person` is missing, nothing else is unmet and no check runs,
  a PR that GitHub says conflicts with its base (`mergeable: false` or `mergeable_state: dirty`) is refused too,
  rather than held for `github_approvals`: no approval lets it merge, and a conflict ends such a hold anyway, so
  holding would only loop. Approvals already in still let the exit, a wait station's exit or a skip pass on a
  conflicting PR. Unknown mergeability is no conflict. `finish` is refused with `cannot leave <Station> through its exit yet, as conditions it
  requires are not met:` (or `through the outcome` and its name), a line for each, and the station's other
  outcomes; the run goes on, so the agent can choose another exit. `merge_pr` refuses the merge naming each, ending
  `; it cannot merge`.
- **Held.** When nothing is refused, checks still running hold the work item for `pr_settled`, and approvals on GitHub
  not given yet hold it for `github_approvals`, checks first. The run ends held with the station itself as its exit,
  so no agent runs while it waits (see [Holding for a merge](#holding-for-a-merge)). A spawned run is not held: its
  finish is refused, to be called again later.
- **GitHub unreadable.** A work item with no PR, no GitHub client, a failed read of the PR, its threads, checks or
  reviews, or a token login that cannot be read makes no condition count as met, and refuses rather than holds:
  `<what> could not be read from GitHub (<why>), so no condition counts as met. Call finish again`.

When the work item's PR is merged on GitHub, `finish` does not judge the exit's `requires`, at any station: they exist
to hold back a merge, and that merge has already happened, so the work item leaves through the exit. The merged state
is read only when a condition is unmet or would hold, so an exit whose conditions all hold costs no extra read. A
failed read counts as not merged, and the refusal adds a line saying why the PR could not be read. A
`github_approvals` hold that a person's merge ends (see [Holding for a merge](#holding-for-a-merge)) runs the station's
agent once more, and its `finish` leaves through the exit rather than being held again.

### Failure

A station's `max_visits` caps how often a work item may enter it; `end` has no limit. Its visits are the done runs at
it, counted from the latest Retry of a run that failed with its limit reached, and a finishing run counts its own
visit, so skips that lead back to its station cannot enter it past the limit. The limit applies where a finish's
move arrives, after the stations it passes by through their `skip` (see [Skipping a station](#skipping-a-station)): a
station passed by is not entered. When the station at the end of the skips has reached its `max_visits`, the move stops
at the last station before it on the way that has not. At a station that waits_for something, the arrival is judged as
of the finish, and judged again when the wait settles; a wait whose way is full by then goes on waiting, unless it
leads back to its own station, as a hold of `merge_pr` does, which continues the visit it held. When every station on
the chosen outcome's way has reached its `max_visits`:

- while another outcome of the station arrives at a station that has not, finish is refused with an error naming the
  full station and telling the agent to choose another outcome; the run keeps running;
- when every outcome's way has, the run fails with the reason `<Station> limit reached` and the work item does not
  move. A Retry reruns the agent with a fresh allowance for that station.

The work item's event stream sends the done entry, then `{"type":"moved","seq":n,"station":"review","number":1}` for a
move, and stays open for the next visit's entries. It ends after the status `done` at `end`, or `failed`.

### Skipping a station

A station's `skip` is judged each time a work item is about to enter it: when a `finish` sends it there, and when a
settled wait moves it there (see [Wait stations](#wait-stations)). Its `when` is judged for the finishing run, or the
run that held the wait, as an exit's `requires` are (see [Exits and conditions](#exits-and-conditions)). When every
condition holds, no agent starts there and the work item goes on to the skip's `to`, whose own `skip` is judged next,
and so on until a station whose conditions do not hold, or `end`. A station already passed over in the chain ends it
there, so skips that lead in a circle cannot loop. When the last station is a wait station, the work item is held there
as for any move into one (see [Wait stations](#wait-stations)).

The whole move is one change: the finishing run's done entry, or the held run's event entry for a settled wait, then a
`skipped` event entry naming each station passed over, in order, then the move to where the chain ends. A skipped
station is no visit, so it does not count toward its `max_visits`. When the skips end at a station that has reached
its `max_visits`, the work item stops at the last station on the way that has not, as under [Failure](#failure). A
settled wait has no run to fail, so when every station on its way is full the work item stays held, and a later check
moves it once a skip opens the way, for example when a reviewer approves again. A wait that leads back to the station
holding it is not held up by that station's limit, also when that station's skip leads to full stations: it goes on
with its visit there. A review station's finish counts as its latest review when the skips after it are judged, so `passed: [<that station>]` sees the pass or
the changes it hands in. A condition that is unmet, would hold, or cannot be read from GitHub lets the station run: an
extra review is better than a missed one. A spawned agent is never skipped: `spawn` at a station with a `skip` always
starts its agent.

Two reviewers in a row, each passed over once it has approved:

```yaml
# review-altair.md
next: review-polaris
skip: { when: { approved: [altair] }, to: review-polaris }
```

```yaml
# review-polaris.md
next: merge
skip: { when: { approved: [polaris] }, to: merge }
```

With altair and polaris both approved, a work item whose build run finishes into `review-altair` is at `merge` with no
agent run at either review, and the build run's history shows `review-altair` and `review-polaris` skipped. With only
altair approved, it is at `review-polaris` with a run queued there.

## Waiting

An agent at a station that lists `ask_person` may ask the person a question instead of finishing. In one change the
engine appends the run's question entry and moves the run to `waiting`; the agent's turn then ends. A waiting run holds
no working slot, so other work items' runs go on, and it keeps its worktree, its uncommitted work and its claude
session for the reply. The work item reads `needs-input` until then. A waiting run survives a restart: only running
runs are failed by one, and only those whose runner holds no live turn (see below).

## Holding for a merge

A station with `waits_for: pr_merged` and a prompt runs its agent as any station does, but the work item does not
leave when the agent finishes. `finish` there is refused with `cannot leave <Station> yet: it waits for pr_merged and
the work item has no PR` until the work item has a PR (from `open_pr`, here or at an earlier station). In one change the
engine then appends the done entry, ends the run done, and holds the work item at the station with the chosen exit
stored; it moves nothing, queues nothing and leaves the issue's station label. The work item reads `needs-input`,
waiting on GitHub (see [web-api.md](web-api.md)), and its event stream sends `status: waiting` after the done entry.
An exit that leads back to the station itself is neither refused nor held: it moves at once.

Review and merge happen on GitHub, by people. After every poll of GitHub, whatever its result, the engine reads the PR
of each held work item:

- merged: in one change it appends an `event` entry, `{ event: "merged", pr, at }`, to the held run, ends the hold
  and moves the work item to the stored exit with its next agent queued there, as `finish` does; it then sends the
  entry, then the move (or `status: done` at `end`), and swaps the station label;
- open: the work item keeps waiting;
- closed without merging: it keeps waiting, and the engine logs the work item and PR on every pass. Reopening and
  merging the PR ends it;
- GitHub failing: logged; the next pass tries again.

At a wait station whose exit has `requires`, a wait that is over settles only once those conditions hold too, judged
as `finish` judges them (see [Exits and conditions](#exits-and-conditions)), since no agent there calls `finish`. While
one is unmet, only waited for, or cannot be read, the work item keeps waiting and the next pass judges again, logged,
also when the wait ended because the PR merged.

`person_approval` settles the same way, with `{ event: "approved" }`, once a trusted login other than the token's own
approves the PR's head commit and no trusted login's latest verdict requests changes; a merged PR settles it too. Held
by `merge_pr`, with the agent station itself as its exit, it also settles, with `{ event: "changes_requested" }`, when
a trusted login other than the token's own has `CHANGES_REQUESTED` on the head commit as its latest verdict, and, when
the merge exit requires `threads_answered`, with `{ event: "threads_open" }`, on an unresolved review thread whose
last comment is by a trusted login other than the token's own and is not the factory's own comment: a reviewer such as
CodeRabbit may post a `COMMENTED` review and withhold its approval until its threads are answered. Without
`threads_answered`, an open thread is not the hold's business, so it waits on for the approval. A login that
`outside_reviewers` names is never a person here, even when it is trusted. Each thread carries the id `read_pr` shows (`PRRT_…`), which
`answer_thread` takes; its reply ends with the factory's comment marker, so it is the factory's own comment, and the
thread is no longer open to the hold until the reviewer replies in it again. A thread the factory answered last does
not settle it, and resolving a thread does not settle it either: with no thread left to answer, the hold stays until a
trusted login other than the token's own approves the head, or answers in a thread again. Such a hold also settles,
with `{ event: "conflict" }`, when the PR has conflicts with its base by `merge_pr`'s own rule (`mergeable` false, or
`mergeable_state` `dirty`), so the next agent's `merge_pr` refuses it and the agent picks its exit: GitHub will not merge
it, and no approval can help. The conflict comes first, before requested changes, threads and the approval, and needs no
readable reviews, threads or token login; a PR whose mergeability GitHub has not worked out yet is not treated as a
conflict, so the conflict check does not end the hold. The next agent's handoff says that the PR has conflicts with
its base. Requested changes come next, then open threads,
then the approval; while the threads cannot be read, it keeps waiting even on an approval, and the next pass tries
again: an open thread may be what the read missed, and `merge_pr` refuses a failed read of the threads too. As
`merge_pr` does, each pass reads the token's login again when its kept read failed, once, for both the verdict and the
threads check, and while it stays unknown the factory's own reviews and answers cannot be told apart, so the hold keeps
waiting, whatever its exit and even on an approval, and the next pass tries again. A wait whose exit is past the station, at a wait station or an agent one, settles on none of these, nor on a conflict, as that exit is past the
approval: it reads no threads, so an approval of the head settles it even with a thread open, and requested changes
keep it waiting. A latest `CHANGES_REQUESTED` on an older commit settles nothing: the hold stays, with no agent running,
until that reviewer approves the head, which settles it as `approved`, or someone requests changes on the head.

While a work item is held for `person_approval` or `github_approvals` with a PR, the repository's `review_request` in
`.factory/repo.yaml` (see [definition.md](definition.md)) asks its reviewer again: a reviewer such as CodeRabbit refuses
a review at its rate limit and never asks itself again. After settling the waits that are over, each pass reads the file
from each held repository's default branch once, and posts the request's `comment` verbatim on the PR with the main
token once `every` has passed since the hold began, and again each time another `every` has passed since the last
request. A reviewer's rate limit is per repository (about one review an hour on CodeRabbit's free plan), so a pass
posts at most one request per repository, and only once `every` has passed since that repository's latest request on
any hold, ended ones too. It goes to the due hold asked longest ago, a hold not yet asked counting from when it began:
the oldest hold first, ties broken by work item, and the others in turn on later passes. A PR that has a conflict with
its base (by `merge_pr`'s rule; unknown mergeability is no conflict) gets no request: that does not count as a try, and
the pass's request goes to the next due hold in the repository. An `APPROVED` or `CHANGES_REQUESTED` review by the request's `reviewer` (compared case-insensitively) on the
PR's head commit stops the requests, as does a closed PR; such a review on an older commit does not, nor does a
`COMMENTED` one. A missing file, or one without `review_request`, posts nothing; a file that cannot be read or parsed is logged
and the repository is skipped that pass. Each request is recorded in the store before it is posted, so a restarted
server keeps counting from the last one, for each hold and for the repository, and a crash between the two loses one request rather than posting it twice;
a failed post is logged and still counts as the try.

A hold gets at most `tries` requests (default 6, six hours at the default `every`); a new hold, also one at a later
wait station the work item moved on to, starts again at zero and counts its first `every` from when it began.
The `tries` and `every` the file names now apply to holds already asked too: lowering `tries` to the requests a hold
already got makes it spent, raising it asks again. A hold that ended between a pass reading it and recording its
request gets none. A held work item whose approval is in but whose way on is full (see above) stays held and is asked
again like any other. After the last try the engine posts nothing more on that hold. Once the last request is `every` old and the reviewer
still has no `APPROVED` or `CHANGES_REQUESTED` review on the head, the hold is spent: the work item waits for a person,
not for the reviewer, and the web API names the reviewer in `reviewerSilent` (see [web-api.md](web-api.md)), so the
page says `Waiting for you: <login> did not review PR #<n>`. Each pass reads the PR of a hold that got its tries and
records its head, and reads the reviews until it sees such a review on that head; it records it, and the hold is no
longer spent. A push of a new head without such a review makes the hold spent again, with no more requests. Each request keeps the
`reviewer` the file named when it was posted, and each pass records the file's current `tries` and `every` on the hold,
so whether a hold is spent is read from the store.

`person_reply` settles on an unresolved review thread whose last comment is by a trusted login other than the token's
own and is not schematicx's own comment, with the token's login read again as above, and keeps waiting while it stays unknown; a merged PR does not settle it. At a wait station it moves on as above. At an
agent station the work item does not move: in one change the engine ends the hold, queues a run of the same agent that
resumes its claude session with the replies inside `<review_threads>`, puts the `{ event: "replied" }` entry first on
that run so the agent's chat shows it, and records the replied comments, which never wake that work item again. A new
comment does.

`github_approvals` is the engine's own hold for an exit's `requires.approved` (see
[Exits and conditions](#exits-and-conditions)), not a `waits_for` a station can set. When `finish` or `merge_pr` finds
that the only unmet conditions are approvals on GitHub from outside reviewers or the person not given yet, the run ends
held with the station itself as its exit, keeping the chosen outcome, so the hold survives a restart. Each wait pass
reads the PR's reviews; once every name is met, or one of them requests changes on the head, the hold settles and the
station's agent runs again and calls `finish` (or `merge_pr`) again, which then leaves or refuses. A dismissed approval
is not met, so the hold goes on until that reviewer approves again.

A `github_approvals` hold also settles with `{ event: "conflict" }` when the PR has conflicts with its base by
`merge_pr`'s rule (`mergeable` false, or `mergeable_state` `dirty`): GitHub will not merge it, so no approval can help.
The conflict check comes before the reviews, so an approval, a failed reviews read or an unknown token login does not
hide it. While GitHub has not worked out the PR's mergeability, the conflict does not settle the hold; approvals or
requested changes still do. The station's agent then runs again, and its handoff says that the hold ended because the PR
had conflicts with its base, so it resolves the conflict if it is still there or picks another exit. The same line
is in the handoff after any hold that a conflict ended, and in a retry's after the run that followed it failed.

With `threads_answered` on the hold's exit, a `github_approvals` hold also settles with `{ event: "threads_open" }` on
an unresolved review thread whose last comment is by a trusted login other than the token's own and is not the
factory's own comment: a reviewer that only comments when it finds something, and approves once nothing is open,
would otherwise never end the hold. The order is `person_approval`'s: a conflict first, then requested changes on the
head, then an open thread, and only then the approvals. A failed threads read or an unknown token login keeps the
hold, also with every approval in, as the factory's own answers cannot then be told from a reviewer's. The station's
agent runs again, and its `finish` is refused naming the threads to answer. Without `threads_answered`, an open thread
changes nothing.

### Wait stations

A station with `waits_for` and no prompt is a wait station: no agent runs there, it only waits, and it has a single
`next`. A move into it, from `finish` or from a settled hold, sets the work item at the station and holds it there in
the same change, with the station's `next` as the exit; it queues no run and starts no claude. The issue's station label
moves to the wait station as for any move. The event stream sends `{"type":"moved","seq":n,"station":"merge","number":0}`
(number 0: no agent) and then `status: waiting`. The work item reads `needs-input`, waiting on GitHub, and its agents
list has none at the wait station. The hold belongs to the work item's latest run, the agent run before the wait
station: when the PR merges, the `event` entry goes on that run, and the work item moves to `next` as above. A work item
that enters a wait station without a PR keeps waiting, and the engine logs that it has no PR on every pass. Should a
queued run at a wait station ever be found, it fails, saying the station is a wait station, without starting claude.

Holds live only in the database, so they survive a restart: the restarted server checks them on its first pass, and
the restart's recovery, which fails the running runs whose job no separate runner holds, leaves them alone.

## Merging

The merge station is the station that lists `merge_pr`; its agent merges the work item's PR with that tool, whose gates
[definition.md](definition.md) lists in order under "Pull request tools". Who may merge at all is set by `may_merge` in
the home's `config.yaml` (in `gateway.yaml` for `schematicx engine start`, whose gateway also refuses the merge of any
other repo's pull request) and by `.factory/repo.yaml` on the repository's default branch.

**Review gate.** When a review station (an agent station with `read_pr` and none of `Edit`, `Write`, `Bash` and
`merge_pr`) finishes toward the merge station, or a spawned review finishes with a pass, the pass is for the commit the
review read: the head its last `read_pr` showed, else the commit its checkout was on. A run that resumes the review's
claude session after a person's reply keeps what that session read; a turn that starts afresh, as codex does without a
thread after a reply or for the finish reminder, reads its checkout's commit again. `finish` reads the PR's head commit
and, when it is that commit, stores it on the run as its reviewed head. When the PR's head is another commit, the pass
is refused, naming both commits, and the reviewer calls `read_pr` to read the new diff before finishing again; when no
commit is known to be the one it read, the pass is refused asking for `read_pr`; while the head cannot be read, `finish`
is refused, to be called again.

**What merge_pr checks.** `merge_pr` still checks, in its own order, that the PR is the work item's own and open, who
merges (`may_merge` and `.factory/repo.yaml`), that the PR does not change `.factory/repo.yaml`, that GitHub can merge
it (no draft, no conflict, mergeability known), and the approval gate below when `review` or `create_issue` asks for a
person. It has no review, thread or check rule of its own: those are the conditions on the merge station's exit to
`end`, or on its only exit when none leads to `end`; without `requires` there, or without one such exit, it refuses
to merge. It reads the PR's head once and judges those conditions on that head, as `finish` does (see
[Exits and conditions](#exits-and-conditions)). An unmet condition, such as `passed` naming a review whose latest run
stored no head, refuses the merge naming each one; checks still running or approvals on GitHub not given yet hold the
work item; a failed read of GitHub refuses. The merge itself is pinned to the head the conditions were judged on, so
GitHub refuses it should the head move between the gates and the merge.

A commit pushed after a review no longer stops the merge by itself: a `passed` review counts for the work item, not
for one commit, and an identity's or an outside reviewer's approval counts on any commit. A person's approval asks
for the head: for `person` in `approved` and at the approval gate it must be of the head commit. A repository that
wants every push to need an outside reviewer's new approval too turns on GitHub's
[dismiss stale pull request approvals when new commits are pushed](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches#dismiss-stale-pull-request-approvals-when-new-commits-are-pushed)
in its branch protection or ruleset: a dismissed approval on GitHub counts no more, so the work item waits for a new
one.

The factory's own branch update (see "Up-to-date gate") makes a new head, a merge commit of the base into the branch,
and approvals count on it by the rules above: no approval is carried over. Each kind of approval fares differently:

- An identity's approval is its stored `review_pr` verdict, not its review on GitHub, so it counts on any commit and
  still counts after the update, also when GitHub dismisses the identity's review.
- An outside reviewer's approval is its latest review on GitHub, on any commit, so it still counts after the update
  unless GitHub dismissed it.
- A person's approval, for `person` in `approved` and at the approval gate alike, counts only on the head, so a person
  who has to approve does so again on the updated head, which is what is merged.

With dismiss stale approvals on, GitHub "records the state of the diff at the point when a pull request is approved", and
dismisses the approval as stale "if the diff changes from this state (for example, because a contributor ... clicks
**Update branch** ...)", and also "if the merge base introduces new changes after the review was submitted"
([protected branches](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches#require-pull-request-reviews-before-merging),
[rulesets](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/available-rules-for-rulesets#require-a-pull-request-before-merging)).
A review GitHub reports as DISMISSED counts no more for an outside reviewer or a person: a lost approval of an
outside reviewer or `person` that `approved` names holds the work item for `github_approvals`, and a missing person's
approval at the approval gate for `person_approval`, as today; either way it waits at
the merge station for a new approval, with no run at the stations before.

**Approval gate.** A work item filed by a station's `create_issue` needs a person's approval as that tool's `approval`
setting says: by origin. Any other work item, or one whose origin sets nothing, follows `review` in the repository's
`.factory/repo.yaml`. When approval is needed, a trusted login other than the token's own must approve the PR's head
commit, and no trusted login's latest verdict may request changes; while the token's own login cannot be read, no
approval counts. Requested changes on the head commit make `merge_pr` refuse. A latest request for changes only on an
older commit does not: the request waits for that reviewer's new review of the head, and `merge_pr` holds as for a
missing approval. A login that `outside_reviewers` names never counts as a person, even when it is trusted. Open
review threads are no part of the gate: they refuse the merge only through `threads_answered` on the merge exit, naming
each such thread by `path:line` and the author of its last comment, even when the head is approved. The agent that
answers it reads each thread's id from `read_pr` and replies with `answer_thread`: that reply is the factory's own
comment, so the thread no longer counts until the reviewer replies in it again. The exit's conditions are judged before
the gate holds, so a thread to answer or a failed check sends the work item back rather than waiting for a person.
Without the approval and with nothing refused, `merge_pr` ends the run held for `person_approval` with the merge
station itself as its exit (see "Holding for a merge"): once a person approves the head, the work item moves to the
merge station again, and its next agent there calls `merge_pr` again. The old request for changes does not end the
hold. A requested change on the head brings it back to the merge station too: `merge_pr` then refuses with the
requested changes, and the station's rules send the work item back. With `threads_answered`, so does a trusted
reviewer's thread to answer: `merge_pr` then refuses, naming the threads.

**Check gate.** With `checks_passed` on the exit to `end`, `merge_pr` reads the check runs and commit statuses on the
PR's head once and answers at once; it never waits for checks inside the call, whose answer the station cuts off after
300 seconds. Every check passed, or there are none: it merges. A failed one refuses the merge. Some still running: it refuses naming them and ends the run
held for `pr_settled` with the merge station itself as its exit, so no agent runs while the checks do. Each wait pass
reads the checks on the PR's head again, and once none runs, whether they passed or failed, the hold settles with
`{ event: "settled" }` and the work item moves to the merge station again, whose next agent calls `merge_pr` again: it
merges, or refuses the failed check, and the station's rules send the work item back to build. A merged PR settles the
hold too.

**Mergeability gate.** GitHub works out whether a PR can merge lazily, in the background, after every move of its base
branch, so it reads unknown for a few seconds after each merge into main. `merge_pr` then answers at once and ends the
run held for `pr_settled` as for running checks, its finish short `waits for merge state`. Each wait pass reads the PR,
which also prompts GitHub to work it out, and the hold settles with `{ event: "settled" }` once GitHub reports it, or
with `{ event: "settled", unreported: true }` once it has lasted 10 minutes. The next `merge_pr` merges or refuses as the
other gates say; finding it unknown again, it holds again after an answered hold, so each hold has its own 10 minutes,
and fails the run after an unreported one, saying GitHub never reported whether the PR can merge.

**Up-to-date gate.** With the branch protection rule "Require branches to be up to date before merging"
([GitHub docs](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches#require-status-checks-before-merging)),
GitHub refuses to merge a PR whose branch is behind its base, and reads its `mergeable_state` as `behind`. After the
conflict and mergeability gates and before the approval gate, `merge_pr` asks GitHub to update a behind PR's branch
(`PUT /repos/{repo}/pulls/{n}/update-branch`, pinned with `expected_head_sha` to the head it read), merges nothing, and
on GitHub's 202, or after a lost answer once the PR shows a new head, records the update, from that head, in a
`{ event: "branch_updated", head }` entry and ends the run held for `pr_settled`, its finish short `waits for checks after
update`. A spawned run is never held, so its `merge_pr` on a behind PR is refused
before any update is requested and sends GitHub nothing; the work item's own merge station updates the branch. That hold judges the new head, not the old one: it
settles once the PR's head is no longer the head it updated from and the new head has checks of which none still runs.
The 10 minutes only bound how long the new head, or its first check, may be missing: GitHub registers a new head's check
suites a little after the update, so a missing head or a head without checks keeps waiting, and past 10 minutes the hold
settles with `unreported: true` and the next `merge_pr` fails the run, saying it timed out waiting for GitHub after
requesting the update, as which of them was missing is not recorded. Once the new head has checks, the hold waits for as
long as they run, whatever the merge state reads. When they have ended with the merge state unknown, the hold settles,
and the next `merge_pr` holds for the merge state as the mergeability gate does, with its own 10 minutes. It checks
this after the PR's files and a known blocker such as a conflict, which still leads to the conflict exit, and before it
can hold for an unknown merge state, so such a hold cannot take the timed-out hold's place. Otherwise the next `merge_pr` reads the PR afresh, so the merge is
pinned to the updated head and the check gate judges that head's checks; a base that moved again during the hold reads
`behind` once more and leads to another update and hold. A merged or closed PR settles the hold as any other. A merge
GitHub refuses with 405 because the head branch is not up to date updates nothing in that call: GitHub's merge state may
still be the one from before the base moved, so `merge_pr` ends the run held for the PR's mergeability, its finish
short `waits for merge state after refusal`. That hold settles as the mergeability gate's does, and the next
`merge_pr` starts over with a fresh read, where `behind` leads to an update. An earlier mergeability hold that settled
unreported does not fail this hold, as GitHub has reported the merge state since. Such refusals are bounded: when the
last three ended runs at the station are holds after one, passing over holds for the mergeability or the checks, the
next refusal fails the run, saying GitHub refused the merge as not up to date four times in a row.

GitHub's refusals of the update each end differently. A 422 saying the expected head SHA does not match means a push
came in between the read and the update; GitHub left the push as it was, since the update was pinned to the head read.
`merge_pr` then reads the PR again, merges nothing, and ends the run held for `pr_settled`, its finish short `waits for
checks on pushed head`, so the next `merge_pr` judges every gate on the pushed head and pins its merge to it. That hold
settles as an update hold does, once the pushed head has checks of which none runs, whatever the merge state reads;
only a pushed head still without checks past 10 minutes settles it unreported, after which the next `merge_pr` fails
the run. A 422 for a merge conflict, or a PR that GitHub reports `dirty` or not
mergeable after the update, is refused with the conflict gate's wording, "it has conflicts with its base", so the
station's rules send the work item where a conflict goes; an update hold that ends on a conflict settles with `{ event:
"conflict" }`. Any other refusal (403, 404, another 422, a 5xx) is refused as `pull request #n was not updated: GitHub
refused the update: <status> <message>`; the next `merge_pr` reads the PR afresh.

When the answer to the update is lost, or does not come within the request timeout, GitHub may have updated the branch, so
`merge_pr` reads the PR every 3 seconds for up to 30 seconds, within its time limit: GitHub updates the branch some time
after it takes the request. A head that moved off the one the update was pinned to is recorded and held as after a 202, and
a conflict is refused as above. When the head stays, or the PR cannot be read, `merge_pr` is refused saying why the branch
may be updated, with no entry and no hold; a later update is pinned to the head read then, so it cannot update the
same head twice. Updates are bounded: when the last three ended runs at the station are update holds in a
row, the next `merge_pr` that finds the PR behind fails the run rather than update a fourth time, saying the base moved
three times in a row while the checks ran. A hold for the PR's mergeability or for its checks between them keeps the
count, as does a hold after a merge refused as not up to date; any other run, such as one at the station before,
starts the count again.

The engine stores nothing about an update beyond the run's hold and its entry, and reconciles nothing after the
reads that follow a lost answer, or when the engine stops halfway, a push comes in after the wait, or an older engine version takes
over. "Require branches to be up to date" is part of GitHub's rule for required status checks, so where a PR can be
`behind`, GitHub also refuses to merge a head whose required checks have not passed or not started. That is the safety
net: the next `merge_pr` reads the PR afresh and carries on from what it finds, with no head carried over from the wait.
The net holds only while the factory's GitHub credential cannot bypass the branch rules: a token that may bypass them
can merge a head whose checks have not registered yet. The engine does not check whether its token can bypass them, so
a repo that relies on this net gives the factory's app or token no bypass.

`pr_settled` is the engine's own hold for GitHub not having finished with the PR's head, not a `waits_for` a station
can set. A whole `merge_pr` call answers within 4 minutes: every exchange with GitHub it makes, each page of a
listing included, gives up after 20 seconds of its own, and no merge retry starts that the budget cannot hold. The `check` in `.factory/repo.yaml`
is stored only; the engine does not run it.

**Close-out at end.** At the merge station, `finish` toward `end` is refused while the PR is not merged, or when the
work item has none. When a work item reaches `end` with its PR merged, in a factory with a merge station, whether
`merge_pr` or a person merged the PR and whether it ends from the merge station or a later one, the engine closes its
issue and each of its open sub-issues in the issue's own repo as completed, and the issue gets `factory:done`. A
sub-issue in another repo stays open and is logged, as the engine writes nothing there. The branch is kept. Like the
station labels, GitHub only mirrors the store, so a failing call is logged and the move stands.

## Returning to a resume station

At a station with `context: resume`, a visit that brings the work item back to the station, also through an exit of
the station that leads to itself, goes on with the claude session, or the codex thread, of the station's latest done
main-line run of the work item instead of starting a new one; a spawned agent's run is never resumed this way. The
new run stores the session its stream names as its own, so a reply to it, a `wait` for its spawns and the station's
next visit go on with it. A first visit, a station whose earlier run stored no session, and one whose earlier run ran
on another provider than the station's `provider` now, starts fresh with the full prompt. The run builds its prompt
from the station as it reads it when its agent starts, so a definition reload since the session was chosen that makes
the station `fresh` or moves it to another provider starts it fresh as well. The resumed agent:

- is told the work item is back at this station, then gets the `<handoff>` block of what happened since, the issue's
  title and body only when they differ from the text the earlier run started with, and How to finish;
- gets the station's current `prompt`, under a sentence saying it replaces the instructions the session got earlier,
  when it differs from the prompt the session last got or that one is unknown, as for a run from before the engine
  stored it; otherwise the `prompt` is left out, as the session holds it already. A main-line run that starts its
  agent fresh or as a return visit stores the station's prompt then, so a later visit compares with the prompt the
  session last got; a run that resumes a held run's session after its wait keeps the prompt that run stored, and one
  that has no session to resume, as a codex exec for a reply when the earlier turn named no thread, stores it as unknown;
- works in a fresh worktree at `<home>/checkouts/<ref>`, checked out at the branch's current head, so commits made after
  its earlier visit are there; the path is the same on every visit, as claude keeps its sessions per working directory;
- gets a new MCP token and the station's `time_limit` afresh, and its run counts only its own tokens;
- at a review station, holds its checkout's head as its read head until it calls `read_pr`, as a fresh review does,
  since its session's earlier reading was of an older head.

A stored session can be gone (a cleared `~/.claude` or `~/.codex`, another machine, a pruned project), and then
`claude --resume` or `codex exec resume` ends with an error before its stream names a session or thread. The run then
does not fail: it adds a `{ event: "session_not_resumed" }` entry to its history, logs a warning, and runs the turn
again as a fresh session with the full prompt a `fresh` visit gets, the station's `prompt`, the issue, the `<handoff>`
block and How to finish. It falls back once: when the fresh turn fails too, the run fails with that turn's reason. A
reply or a waiting run's resume whose session the provider refuses fails as before.

The run's history opens with the issue and handoff entries as a fresh visit's does. A Retry of a failed run at the
station is the same agent again and starts as Retry always does, replies resume their own waiting run, and spawned
agents are unchanged.

## Retry and replies

A failed run is retried as the same agent; a waiting one goes on with the person's reply. On a retry, before the run
starts, the engine rereads the issue's title and body from GitHub, keeping the stored text when GitHub can't be reached,
so an issue edited to answer a stopped ticket reaches the retried run. The person replies on the
agent's chat page (`POST /api/work-items/{id}/agents/{station}/{number}/reply`, see [web-api.md](web-api.md)). The
engine appends the reply entry at once and starts the run again when a working slot is free, sharing `max_working`
with queued visits, so a reply never jumps past the limit. A replied run waits in the station priority order of
[Running a station](#running-a-station): before visits of equal priority, behind any run at a station with a higher one. Starting it moves the run back to `running`; the turn:

- goes on in the run's worktree, checked out again from the work item's branch when it is gone;
- gets a new MCP token, so the earlier turn's token is refused, and the station's `time_limit` afresh;
- resumes the stored claude session with a prompt that holds the reply between `<person_reply>` tags, with `&`, `<`
  and `>` escaped.

The run then ends as any run does: `finish` moves the work item on, another `ask_person` makes it wait again, and any
other ending fails it, after the one finish reminder. One reply is taken at a time: while a reply waits for a slot,
another answers 409.

## Pausing

The factory MCP's `pause` and `resume` (see [factory-mcp.md](factory-mcp.md#pause)) hold and release the engine's
work. The pause lives only in the engine's memory, beside the `paused` and `resumed` entries it stores for `activity`:
a restarted server is never paused, whatever it was before.

While paused, each time the engine looks for work it still starts the work of agents already running: replied spawned
agents, spawners whose spawns have all ended, and queued spawns, within `max_working`, highest station priority
first and equal priorities in that order. It skips replied main-line runs and queued work items, whatever their
priority, so a work item's own agent answered by a reply, or run again by a retry, stays queued, and a held run at a
high-priority station does not keep a spawned run behind it from starting. The poll pass reads the definition again and, for each factory with a labelled start, each repo's
labelled issues, to keep GitHub's state current, but admits none of them: no station schedule ticks and no hold is
checked. With no labelled start in any factory, the poller lists no issues, so a cleared problem does not establish
that the GitHub connection works, paused or not. A schedule's last tick stays where it was, so a schedule that missed ticks
while paused ticks once after resume, not once per missed tick. Held work items are checked at the first poll pass
after resume, so a wait that ended while paused moves on then. No `review_request` comment is posted while paused, also
not by a pass the pause came during. A pass posts no `review_request` in a repo until `every` has passed since the
repo's latest one on any hold, and then at most one per repo, to the hold asked longest ago. So one that came due while
paused is posted by the first poll pass after resume only once `every` has passed since that repo's latest request, and
when two holds in one repo came due, the other gets its request at a later pass, once `every` has passed again.

`pause` returns only once no work it holds is still being started. Each start of held work, a queued run or a
replied main-line run, an issue's admission, a schedule's tick and the settling of a hold, makes its store change
inside the engine's `Admit`, which reads the pause and makes the change under one lock that `pause` waits for. A
`review_request` is recorded and its comment posted inside `Admit` too. A pass that read GitHub, or listed work, before
the pause therefore starts and posts nothing after it; GitHub is read outside the lock.

A spawned agent's question is answered and resumed as ever while paused: the reply queues the spawn, and the spawn
starts again in its own worktree as soon as a working slot is free, so a spawner waiting on it can still end. Its
spawner, when resumed with the results, may spawn again; those spawns start too. `resume` wakes the engine, so the
held queued runs start at once.

## Restarting without losing work

A running run whose turn's job a runner took and has not ended goes on across a restart of the engine. The run keeps
its grant at the gateway, which the restarted engine renews for the time the run has left, and its MCP token, so its
agent's tool calls are answered again; its time limit keeps the deadline stored before the restart, and each turn's job
carries only the time left until it, and an extension's wait past it, so the runner stops a turn at the run's deadline
while the engine is away. A later turn of the run, a reminder or a fresh session, gets a new MCP token. Each runner
announces itself again every 30 seconds (`runner.DefaultAnnounceEvery`), so the restarted engine learns its places,
counting the run's place among them. The restarted engine
waits up to `RunnerReturnWait`, 10 minutes, for that runner to extend or report on the job. Once it does, its reports are
stored as before: a report sent again is confirmed and not stored twice. The run then ends as it would have without the
restart: done once its agent called `finish`, with one reminder when its turn ended without it, a fresh session when its
session could not be resumed, or failed at its time limit. A runner that does not come back within the wait fails the run
with `RunnerLostReason`, `its runner did not come back within 10 minutes of the engine's restart`, and the removal of
its worktree is stored as a clean-up; the run can be retried as any failed run, also one that asked the person or
waits on its spawns, as its worktree is gone. While a run goes on so, the restart
does not remove every run's temporary folder, only those of the runs it failed.

This holds for the runs of a separate `schematicx runner start`, across a restart of `schematicx engine start`. The
runner `schematicx start` runs in its own process stops with it, so its runs still end with it: the restarted
`schematicx start` fails each of them at once with `RestartReason`, without waiting for a runner that is gone
(`Engine.ProcessHolder`). A stopped engine, on SIGTERM or Ctrl-C, stops only the turns of `ProcessHolder`: it leaves
each turn of a separate runner going, with its job, folders and grant, as a killed or crashed engine does, so an update
is a stop and a start. From the moment it is told to stop, it takes no new call from runners, agents' tools or people
(`httpapi.Gate`): each is answered at once 503 with the header `Schematicx-Not-Taken: stopping`
(`factory.NotTakenHeader`) and `{"error"}` saying that the engine is stopping and did not take the call, so a runner's
client and its relay send it again to the restarted engine. Only the calls of its own runner still go in, so that runner
ends its turns through the server. It starts no new run or clean-up (`Engine.StopStarting`), and ends at once the
calls that stay open and may be sent again unchanged (`httpapi.LongCall`: event streams, and runners' held takes and
lease extensions), without waiting for them. A call it took before always gives its own answer, never one of the gate's:
a take that had already claimed a job gives it to its runner, and one that got nothing answers 204, so the runner's next
take is refused at the door. The other calls it took may finish, with their contexts and their runs live, for at most
`shutdownTimeout` (5 s); only then does it leave the turns to their runners and stop its gateway, so a `finish`, a
question or a GitHub-backed tool already under way is carried out first. The context of a call still under way at that
point is ended, and a call that ends well all the same still answers so. An agent's tool call that fails then may have
been carried out: it answers 503 without `Schematicx-Not-Taken` (`httpapi.WriteCut`), so a runner's relay tells the
agent so instead of sending it again, and a tool's own error result says so after its text. A report that reaches a job
it left to its runner is answered as a call it did not take (`factory.ErrJobDetached`); a last report it stored before
that still ends the run. It waits for the runs it went on with after its own start to end or be left to their runners in
turn, and for no run that goes on elsewhere.

The restart fails every other run it finds running, one whose job no runner took or whose job had ended, with
`RestartReason`, `stopped by a restart`, so each of those turns ends unfinished and has to be retried. `schematicx
start` with its own runner still ends its runs that way. To restart it without losing any run:

1. Call `pause` with a reason. No new run starts; running agents and their spawns go on.
2. Call `factory_status` until `paused` is true and `runningAgents` is 0. `runningAgents` counts running agents,
   main-line and spawned, spawned agents a reply starts again, spawners whose spawns have all ended and wait to be
   collected, and runs waiting on agents they spawned while one of those counts or is queued to start. A spawner
   whose spawns all wait on a person's reply is not counted: it survives the restart like its spawns. A reply to such
   a spawn makes the count rise again. A queued spawn whose spawner is not counted, as it ended first, counts itself,
   as it still starts. An agent that called `ask_person` or `finish` counts until its claude has exited.
3. Until the restart is done, nobody replies to a waiting agent: a reply to a spawned agent starts it while paused, so a
   count of 0 only holds while no reply comes. Agree on this with everyone who can reply before the last check.
4. Restart.

Nothing else is needed: the restarted server is not paused, so queued runs, held work items and new issues are taken
up at once, and a run waiting on a person's reply stays waiting, as it survives any restart.

## Spawning

An agent at a station with `spawns` gets the `spawn` and `wait` tools. `spawn` starts a helper agent at one of those
stations on the same work item, with a title and a message. The spawned agent is the next agent at its station, gets its
own run, prompt and claude session, and works in its own worktree, started at the HEAD of its spawner's worktree,
unpushed commits included; a spawn of a spawn starts at its own spawner's HEAD. A spawner that works in a read-only
folder, as its work item had no repo when its turn began, and called `set_repo` before `spawn`, has no worktree: its
spawn starts at the HEAD of the spawner's checkout of the chosen repo in that folder. At a station that lists `Edit`, `Write`
or `Bash` the worktree is on a new local branch `schematicx/<ref>-spawn-<station>-<n>`, where `<n>` is the spawn's agent
number; the station is in the name because agent numbers count per station. The branch is never pushed: a spawned
agent is not offered `open_pr` or `push_branch`, even when its station lists them. When the spawn's run ends its
worktree is removed and its branch stays in the clone, for the spawner to merge or cherry-pick; a worktree on a branch
that holds uncommitted changes, or whose status git cannot read, is kept instead, for `merge_subissue` to commit. Any other spawn gets
its checkout detached, with no branch of its own. A work item's own branch is never named like a spawn's: a title
whose slug would be is given `issue-` in front. Its prompt is its station's prompt, the message between `<spawn_message>` tags, and a How to finish whose
result goes back to the spawner. It waits for a working slot as any run does, and ends with its own `finish`: done
with its summary and, when its station has outcomes, one of them, or failed. Its finish never moves the work item, which
stays with its spawner at the spawner's station throughout. Its entries and statuses are published on the work item's
event stream with `agent` naming it, and its done or failed status ends neither the stream nor the work item's run.

`wait` takes no arguments. When the agent has no spawned agent whose result is still to come, it answers the error
`You have no spawned agent whose result is still to come, so there is nothing to wait for.` and the run goes on.
Otherwise the run moves to `waiting` on its spawns, and the agent's turn ends. As with a question, the waiting run holds
no working slot, so its queued spawns can start, and it keeps its worktree and claude session; a person cannot reply to
it.

### Spawn limits

Spawning stays bounded. An agent is its work item, station and agent number, so its limits count over every run of
it, resumed or retried. The numbers below are the defaults; a factory sets its own, or `none` for no limit, with
`spawn_limits` in its `factory.yaml` (see [factory.yaml](definition.md#factoryyaml)), and a refusal names the
factory's number. The limits are read from the definition current at each `spawn` call, so a changed one counts for
an agent already running from its next spawn on. After the checks of its arguments, `spawn` refuses with the first
limit that applies, in this order, and stores no run:

1. A spawn of a spawn of a spawn: spawns go at most 2 levels deep. A spawn at depth 2 gets
   `Not spawned: spawns go at most 2 levels deep, and you are a spawn at depth 2.`
2. At most 4 spawns whose results the agent has not collected yet:
   `Not spawned: at most 4 spawns may wait at once per agent.` Once `wait` collects them, the agent may spawn again.
3. At most 12 spawns in all at stations other than review stations, collected ones too:
   `Not spawned: an agent may make at most 12 spawns in all.`

A review station is an agent station with `read_pr` and none of `Edit`, `Write` and `Bash` (see
[What follows from the tools](definition.md#what-follows-from-the-tools)). Spawns at a review station have no limit of
their own and do not count toward the 12, but they still count toward the depth and waiting limits. Whether a station
is a review station is read from the definition current at the `spawn` call, for the new spawn and the counted ones.

The count and the new run are stored under the work item's lock, so two spawn calls cannot both pass a limit.

### Resume with spawns

Each time the engine looks for work, before queued spawns and new work items at stations of equal priority (see
[Running a station](#running-a-station)), it looks for runs waiting on their spawns whose uncollected spawns have all
ended, done or failed. Every spawn that ends wakes it, so a spawner goes on as soon as
its last spawn has ended. When a working slot is free, in one change it marks those spawns collected and moves the
spawner back to `running`. The turn then goes on as a reply's does, in the run's worktree with a new MCP token, and
resumes the stored claude session with this prompt:

```
Every agent you spawned and waited for has ended. Their results are what those agents reported, or Outcome: failed with the reason when an agent failed; deciding what to do next is yours. They arrive between the tags:
<spawn_results>
Station: review
Title: Review the label
Outcome: approved
Branch: none
Summary: The label reads well.

Station: review
Title: Review the docs
Outcome: failed
Branch: none
Reason: stopped at the time limit of 1h
</spawn_results>
```

The spawns come oldest first, separated by a blank line. `Outcome` is `none` when the spawn's station has no outcomes,
and a failed spawn has `Outcome: failed` and `Reason:` in place of `Summary:`. `Branch` is the spawn's own branch, and
`none` for a read-only spawn. A spawn given a `subissue` has a `Sub-issue: #<n>` line after `Branch`; one without
has none. Every value is escaped (`&`, `<` and `>`),
so a summary cannot close the block. A collected spawn's result is given once; the spawner may spawn again and wait
again.

A spawn fails as any run does: claude exits non-zero, the time limit runs out, the agent ends without `finish` after
the one reminder, or its last message starts with `I stopped:`. It ends `failed` with that reason and moves nothing
and writes no label; its spawner gets it as `Outcome: failed` with the reason. Retry only ever looks at the work
item's main line, so a failed spawn has no retry of its own: while its spawner waits, retrying the work item answers
409.

A restart fails a running spawn whose turn's job no separate runner holds with `stopped by a restart`, as it does such
a running run, and removes the spawn's own worktree; its branch stays. A spawn whose job a separate runner holds goes
on, as under "Restarting without losing work". A queued spawn stays queued, and a spawner waiting on its spawns stays waiting. On the
next pass the spawner whose spawns have all ended is resumed with their results, and queued spawns start before new
work items at stations of equal priority.

### Spawned questions

A spawned agent at a station that lists `ask_person` may ask the person as any agent does. Only the spawn waits: its
spawner goes on, or keeps waiting on its spawns, and is resumed only after the spawn has ended. The question, and
the person's reply, are published on the work item's event stream with `agent` naming the spawn. The person replies to the spawn by its station and agent
number, through `POST /api/work-items/{id}/agents/{station}/{number}/reply`; the spawn then resumes its claude session
in its own worktree, on its own branch, and still finishes as a spawn: its `finish` answers `Done. Your result goes
back to <Spawner>.` and moves nothing. A spawner waiting on its spawns is not asking: a reply to it answers 409.

## Usage

What each agent spent and how big each merged PR is, for the Metrics page. Every run stores its tokens in four
kinds: `input_tokens`, `cache_creation_tokens`, `cache_read_tokens` and `output_tokens`, from claude's final result or
codex's usage. From migration 0025 on, claude's input leaves out both cache kinds; claude runs stored before keep
them folded into the input. A retry, a resumed agent and a spawned agent are runs of their own, so each counts once.

`pull_request_sizes` holds `repo`, `number`, `merge_commit`, `title` (the squash subject without ` (#n)`),
`merged_at` (the commit's committer date, UTC) and `changed_lines` per merged PR of a work item. When a work item
moves to `end`, its PR is measured in the background (`Engine.MeasurePullRequest`), and at start, after the restart
sweep, every work item PR of a configured repo without a size is (`Engine.MeasureUnmeasured`), so a failed or early
measure is tried again at the next start. Measuring fetches the default branch (`refs/remotes/origin/HEAD`, else the
one GitHub names) into the factory's clone under the clone's lock (a failed fetch measures with what the clone has),
finds the squash commit by a subject ending ` (#<n>)` on `git log --first-parent`, and then, with the lock let go, runs
`git diff -w -U0 -M <sha>^ <sha>` through `usage.ChangedLines` in the runner, one PR at a time: blank lines are dropped; an added line whose trimmed text equals a deleted
line's anywhere in the PR is moved code and drops out with its pair; each hunk then counts max(added, deleted), so a
modified line counts once; lockfiles (`package-lock.json`, `*.lock`), snapshots (`__snapshots__/`, `*.snap`),
`design/` and binary files count nothing. A PR with no squash commit stores nothing, and a stored row never changes.

`usage.Weighted` is the one place tokens are weighed: input + 1.25 × cache creation + 0.1 × cache read + 5 × output
(the list prices relative to input, so it tracks the plan limit), rounded to the nearest whole token, a half up.
`GET /api/usage` (see [web-api.md](web-api.md)) sums each kind per station over all the runs of a PR's work item
first, then weighs the sums once.
