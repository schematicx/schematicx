# The runner program

`schematicx runner start` runs a runner as a program of its own: it takes the turns and actions of an engine served by
`schematicx engine start`, through the gateway served by `schematicx gateway start` ([gateway.md](gateway.md)), on
this machine or another, and starts the agents in a folder of its own.
[runner.md](runner.md) describes the jobs it takes and [runner-api.md](runner-api.md) the HTTP API it calls them
through.

```sh
SCHEMATICX_RUNNER_KEY=<key> schematicx runner start --gateway http://<gateway-host>:<port> [--dir <folder>] \
  [--name <holder>] [--max-agents <n>]
```

- `--gateway` is the gateway's address, the runner's one address for its work, its agents' tools and its code: the
  gateway passes the runner API and the MCP calls on to the engine and serves the copies of the repos itself.
  `--engine` is an older name for the same flag. Without either the command exits 1 naming `--gateway`.
  It must reach the gateway directly, or through a proxy that passes `Host` on: git requests go to it as requests
  to `localhost`.
- `SCHEMATICX_RUNNER_KEY` holds the key the engine and the gateway were started with. Without it the command exits 1 naming the
  variable.
- `--dir` is the runner's folder, `$SCHEMATICX_RUNNER_HOME` when not given, then `~/.schematicx-runner`. It holds the
  clones under `clones/<owner>/<repo>`, the worktrees under `checkouts/` and the runs' temporary folders under `tmp/`.
  The runner takes an exclusive lock in it (`.runner.lock`), so a second `runner start` on the same folder is refused,
  and writes its pid into the lock file.
- `--name` is the holder it announces itself and takes jobs as, the host name when not given.
- `--max-agents` is how many places it announces, how many agents it runs at once; 1 when not given.

It opens no database and reads no `config.yaml` or definition, and needs no GitHub key: the engine names the repo of
each job, and the runner works in any repo it is asked for. A clone already in `clones/<owner>/<repo>` is used as it is;
making one from nothing through the engine comes later.

## The relay

The runner's agents talk only to the runner. At start it serves a relay on `127.0.0.1` at a free port:

- Each turn's MCP endpoint is given to the agent as `http://127.0.0.1:<port>/mcp/<id>`, an id of the turn's own, and
  each call is forwarded to the engine's endpoint for the run. The registration ends with the turn.
- `http://127.0.0.1:<port>/git/<owner>/<repo>.git` is forwarded to the gateway's `/git/`, its copies of the
  repos. It is each clone's origin, so the agent's git and the runner's hand-overs reach the gateway through it,
  which answers them itself and passes none on to the engine. The
  relay passes on the caller's own `Authorization`, the run's key, and adds none.

A git request the gateway refuses or drops answers 502 at once. An MCP call is held while the engine is away, as during
its restart, and is never sent twice, so a tool that posts to GitHub never posts twice because of a restart:

- The relay reads the call's body once. While a try fails before any of the call could have reached the engine (the
  dial fails), it waits, from 50 ms growing to 1 s, and tries again.
- Once the request's headers were written (the trace's `WroteHeaders`), a failure, such as the connection dropping,
  the time limit passing before an answer, or something in front of the engine answering 502 or 503 (the engine may
  have carried the call out and died before its answer, or the engine stopped while carrying it out), is not tried
  again. The agent gets a JSON-RPC error for its call's id that
  the engine restarted or stopped answering during the call, that it may have been carried out, and to check before
  calling the tool again.
- An answer 503 with `Schematicx-Not-Taken` (`factory.NotTakenHeader`) is the engine saying that it is stopping and did
  not take the call, so the relay holds the call and sends it again as for a failed dial, until the engine is back.
- A held call is cut at the turn's time limit (504) and when the turn ends (502), so no call hangs while the engine is
  away.

The relay does not use the transport's own retry of idempotent requests for this; POST is not one of them.

`schematicx start`'s own runner uses the relay for MCP too; its clones keep the gateway's address as origin.

## While the engine is away

A turn goes on when the engine cannot be reached. An extension of the job's lease that fails is logged and tried
again; only the engine's refusal, or a stop in its answer, stops the turn.

Each report the engine has not stored yet is held as a numbered JSON file in `held-reports/<job>/` of the runner's
folder (`Local.HeldReports`), and sent again, in order, once the engine answers; the file goes once the engine stored
the report, and the job's folder with the turn. At most 10 000 reports of a turn are held (`Local.MaxHeldReports`);
past that the runner stops the turn and logs it, holds none of the output that still comes, and still sends every
report it holds. A report the engine failed to
take is sent again every 2 s (`Local.ReportRetry`), beside the client's own retries.

Since no engine may be there to stop it, the runner stops each turn itself at the turn's time limit, counted from
when it took the job, and sends its end with `TimedOut` set once the engine answers.

The held reports are for memory and size only: a runner that starts again clears them and does not resume its turns.

When the engine refuses the runner's key (a 401 answer) while the runner is not stopping, the runner goes on trying, as
the engine may be started again with its key. It logs the refusal once, naming `SCHEMATICX_RUNNER_KEY`, and then at
most once a minute, also across separate refusals and a drain that meets one, instead of a line for each failed take,
announcement and extension. An extension refused for the key leaves the turn running. A report refused for good stops its
turn, draining or not, whatever the reason: the key, the job or the report itself. That is logged outside the limit,
with one line for each turn.

## The git identity of commits

Commits made in the runner's folders take git's identity there: the runner's commits for `merge_subissue`, of what a
spawn left uncommitted and of the merge, and the commits the agents make. When git's settings have no `user.name` or
`user.email`, those commits are made as `Schematicx <schematicx@example.com>`. To commit as someone else, run
`git config --global user.name "<name>"` and `git config --global user.email "<name>@<domain>"` as the user the runner
runs as, or set them in the clone under `clones/<owner>/<repo>`. Settings that are there always win; Schematicx never
changes them.

The agents get the fallback from a file `agents-<hash>.gitconfig` in the runner's home, which `GIT_CONFIG_SYSTEM` names
in their environment and which includes the machine's own system settings, or those the runner's own
`GIT_CONFIG_SYSTEM` names; a relative path there counts from the folder the agent starts in. Each such file of system
settings has its own `agents-<hash>.gitconfig`. Git ranks system settings lowest, so an identity an
agent or a test sets in a repo of its own wins too.

## What the agents do not get

Neither the gateway's address nor the runner's key reaches an agent's environment, arguments or MCP settings. The agents'
programs, their git and the hooks it runs get none of `SCHEMATICX_RUNNER_KEY`, `SCHEMATICX_RUNNER_HOME`, any variable
whose value names the host and port in `--gateway`, and the GitHub key variables (`GITHUB_TOKEN`, `GH_TOKEN`, …).

The runner is not told the engine's address, so it cannot find a variable that names it: keep the engine's address out
of the environment `schematicx runner start` gets.

## Stopping

```sh
schematicx runner stop [--dir <folder>]
```

The first Ctrl-C (SIGINT) or SIGTERM drains the runner: it announces itself draining, so the engine gives it no new
run, and the tickets waiting for a place stay waiting. The running agents finish, and the runner goes on taking the
turns and actions of the runs that hold its places, until no run holds one and their folders are cleaned up. Then it
exits 0. Stopped before the engine answered its first announcement, it announces itself draining, giving that up to 5 s:
when the engine takes it, the runner drains as above, as the engine may have taken the first announcement too, and
otherwise it exits without taking a job. The engine ignores the first announcement when it arrives after the draining
one, so the runner stays draining there until it starts again.

A second Ctrl-C during the drain stops the running agents at once, as a run's stop does: each agent's program and its
children are killed with their process group, the turns' ends are sent to the engine, and the runner exits. A further
SIGTERM, such as a second `runner stop`, is logged and leaves the drain going. Either
way every run's temporary folder is cleaned as after any turn, and no process the runner started is left.

When the engine refuses the runner's key (401) during a drain, also on that first draining announcement, as after the
engine and the gateway started again with another `SCHEMATICX_RUNNER_KEY`, the runner stops waiting: the engine takes no
report, extension or end from it any more. It stops any running agents at once, as a second Ctrl-C does, and their runs
fail at the engine when their leases pass. Then it exits 1, saying that the engine refused the key in
`SCHEMATICX_RUNNER_KEY`, and lets go of the lock. An engine that is only away, unreachable or answering 5xx, is still
waited for, and so is one behind a proxy that answers a 401 of its own.

`runner stop` does the first Ctrl-C for a runner in another terminal: it reads the pid from the folder's
`.runner.lock`, sends it SIGTERM, and waits until the runner has let go of the lock, printing that it stopped. `--dir`
is found as for `runner start`. With no runner on the folder it exits 1 saying so.

## Not yet

Fetching with the runner's own key and making a clone from nothing through the gateway follow later.
