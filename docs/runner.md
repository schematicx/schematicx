# Runner

How the engine hands agents' turns and the work in their folders to runners. [engine.md](engine.md) describes the rest
of the engine, and [runner-program.md](runner-program.md) the runner as a program of its own, `schematicx runner start`,
with its relay, which holds agents' MCP calls while the engine is away.

The engine calls nothing in `internal/runner`: it names only the data of its requests, answers and announcements, and
reaches a runner only through the jobs below, so a runner can be another program. A forbidigo rule in `.golangci.yml`
fails on `runner.Work`, `runner.Local`, `runner.Folders` or `runner.Agents` in `internal/engine`'s non-test files, and
`internal/engine/runner_guard_test.go` on any other use of `internal/runner` beyond its data.

## Runners and places

A runner announces itself with `Engine.Announce`: its holder name and a `runner.Announcement`, how many runs it works for
at once, its places, and, by provider, why it cannot start that provider's program (`Unavailable`). `runner.Local`
announces itself as it starts, before it takes a job, with what `Work.Unavailable` says of claude and codex then;
`cmd/schematicx/start.go` gives it `max_working` places. A later announcement of the same holder replaces the earlier
one, and every announcement wakes the engine. A run that some runner can run starts only while such a runner has a
place no run holds; with no runner announced, waiting work starts nothing and stays waiting. A run takes a place only on a runner that did not announce its station's provider unavailable. A starting run
of a work item whose folders such a runner has, the runner where a run of it last took a place, waits for a free place
on that runner, even when another has more, as only that one holds its checkouts. Any other starting run takes a place
on the runner that can run its provider with the most free places, the first by name among equal ones. When runners
are announced but none can run the provider, the run starts and fails before its folder is prepared or its turn is
given out, without taking a place, so also while every place is busy, with a reason such as
`no runner can run Codex; remote-1: cannot start codex: not found`, followed by each runner's own reason. A run whose runner announces its provider unavailable again after the run took its place fails
the same way with that runner's reason. A turn's job waiting when its runner announces the job's provider unavailable
is not given to it: `Engine.TakeJob` ends the job instead, and the run fails with `runner <holder> cannot run Codex: …`.
A run holds its place from its start to its end, so a run waiting for a reply or for its spawns holds none. Each of its turns' jobs
goes to that runner only: `Engine.TakeJob` gives a holder only the jobs of runs holding its places. The places live in
the engine's memory, so each runner announces itself again every 30 seconds (`Local.AnnounceEvery`), draining once it
drains, and a restarted engine learns its places from the next one, counting the places of the runs it went on with.

A runner that is going away announces itself draining (`Announcement.Draining`), with its places as before. While it
drains it counts as having no free place: no new run takes one of its places, not even a run of a work item whose
folders it has, which waits instead. The runs already holding its places keep them, and their turns' jobs and their
work items' actions still go to it. An action of a work item no run took a place for goes to a runner that is not
draining before one that is. The runner learns how many runs still hold its places with `Engine.HeldPlaces`; once
that is 0 it may exit. A later announcement without `Draining` makes it take new runs again.

## Jobs and reports

The engine starts no agent's turn itself: it stores each turn as a job, a row of `jobs` holding the turn's
`runner.TurnRequest` as JSON, and waits for a runner to take it and report how it went. `runner.Local`
(`internal/runner/jobs.go`) is the program's own runner, started with the engine in `cmd/schematicx/start.go`; it takes
jobs through `Engine.TakeJob` as the holder `local`, which waits until a turn of a run holding one of its places has a
job no runner took, gives the oldest, and records the holder and a lease. The runner starts the turn with `runner.Work.Start`, many at
once, and ends it when the answer to one of its extensions or reports carries the job's stop.

The engine stops a turn by cancelling its context, with the cause `StopRun`'s reason, the station's time limit or the
end of `FinishGrace` after finish. Once that context ends, the waiting turn records the cause on the job as a
`runner.TurnStop`, plain data a runner in another program can read: `stopped` with the stop's reason, `time_limit`,
`finished`, or `abandoned` when the engine stops waiting for the turn, as when it shuts down. Every later answer of
`Engine.ExtendJob` and `Engine.ReportJob` carries it. `ExtendJob` extends the lease and then waits until the job's stop
is set or a third of the lease has passed, whichever comes first, so the runner learns of a stop at once: `runner.Local`
starts its next extension as soon as one is answered, but no sooner than `ExtendEvery` after the last started. On a
stop it kills the turn's program and still sends the last report with the turn's end. The run's failure reason comes
from the engine's own cause, as before: the stop's reason, `stopped at the time limit of …`, or the finish.

A job belongs to its holder until its lease ends: `Engine.JobLease` after it was taken, 30 s by default
(`engine.DefaultJobLease`). The holder extends it with `Engine.ExtendJob`, which moves the end to a lease from now and
answers it, and refuses a caller that is not the holder, a job that has ended or a lease that has passed. `runner.Local`
extends each job it holds at most every `ExtendEvery` (10 s by default, a third of the lease, so one late extension
does not lose the job) and stops the turn when an extension is refused. While the turn waits for the job's last report, the
engine watches the lease; once it has passed without an extension, the job is ended and the run fails with the reason
`runner <holder> did not extend its job in time`. The holder's later reports and extensions are refused and change
nothing. Lease ends are stored to the millisecond.

The runner sends the turn's output back through `Engine.ReportJob` as reports numbered from 1: one for each line's
outputs, with the session named so far, and a last one carrying the turn's end. Each report is stored in one write: its
entries as the run's entries, published as they are, the session once, and its number as the job's last report; the last
report also ends the job, and the waiting turn goes on with its end. A report whose number was stored already is
answered as confirmed and stores nothing, so one sent twice is stored once. One that skips a number is refused with the
number the job waits for, and the runner sends again from there. A new report from a runner that is not the job's
holder, or on a job that has ended, is refused with `factory.ErrJobRefused` and stores nothing, and so is a report whose
outputs cannot be read. A failing store fails the report and the run: the runner logs the failure and sends the report again, and stops the
turn once the engine refuses it as one of an ended job.

A refusal is for good; a failure on the way, such as a dropped connection, is not, and `runner.Client` sends the call
again until it is answered. When the engine refuses a report of the job's own holder for good while the job is going,
it ends the job and the run fails at once with the refusal as its reason, `runner <holder>'s report was refused: …`,
rather than when the lease lapses; a refusal of another runner's report leaves the run alone. `runner.Local` stops the
turn, and with it the extensions, on a refusal for good: `factory.ErrJobRefused` from Jobs, or its own giving up after
three refusals in a row or an expected number it cannot send from, which answers `factory.ErrJobRefused` too. A report
the runner API refuses as a call, as one over its body limit, never reaches the engine: `runner.Local` then sends the
turn's end failing with that refusal under the refused report's number, so the run fails at once with it.

Reports and actions' answers are not cancelled with the runner's context, so the turns' last reports are still sent at
shutdown. Once that context has ended, a turn's reports together get `ShutdownReportLimit` (5 s by default), and each
answer gets it too, so one that cannot be delivered does not hold up the shutdown: when the reports run out of it, the
runner logs it and still tries the last report with the turn's end, within a limit of its own, and logs that too when
it cannot be sent. A turn thus holds up the shutdown for at most twice the limit.

A turn whose job no runner took when the turn is stopped ends the job untaken and starts no agent. `Engine.Recover`
ends every job left by an earlier process, taken or not, before any runner can take one: no turn waits on it any more.

## Actions

Everything done in the runs' folders between turns, preparing and removing worktrees and temporary folders, reading
diffs and heads, handing commits over to the gateway, merging spawns, saving design files and writing PR summaries, is
an action: a `runner.ActionRequest`, which names one `runner.Work` method and its arguments as plain data, answered
with a `runner.ActionAnswer`, that method's result and the text of its failure. `Engine.act` stores each as a job of the
kind `action` and waits for its answer; a runner takes it with `Engine.TakeAction` and answers it with
`Engine.AnswerAction`. `runner.Local` takes actions beside its turns, as many at once as come, since they hold no place,
and carries out each with `Work.Do`.

- **Routing.** An action of a work item goes to the runner where a run of that work item last took a place, as that
  runner has its folder; before any did, to the announced runner with the most places, the first by name among equal
  ones. With no runner announced, an action waits until one is.
- **Order.** A work item's actions are asked one at a time, in the order asked, and after the clean-ups of that work
  item going; actions of different work items go at once. When an action's caller stops waiting after a runner took
  it, as when its agent is stopped, the caller is answered at once, but the work item's next action or clean-up waits
  until that runner answered or the action's deadline passed, as the runner may still be carrying it out. The
  exception is `wait_clone`, which touches no worktree: it waits for no action or clean-up of its work item, and none
  waits for it, so a retry can ask for its branch while a stopped run's `wait_clone` is still outstanding.
- **Time limit.** A runner has `Engine.ActionLimit` to answer an action. When it is not set, that is 10 minutes
  (`engine.DefaultActionLimit`), and an hour (`engine.DefaultTimeLimit`, a run's own default) for a push, a merge of a
  spawn and preparing a worktree, which run the repo's hooks or a clone. It is less when the caller's context ends
  sooner, or the time limit of the action's run while its agent runs, also for an action an agent's tool asks for.
  What the engine asks once the agent has ended, such as the run's clean-ups, gets its own limit, and the run's tools
  refuse a call from then on, so a late one starts nothing under that limit. The engine goes on with the run's end
  only once the calls admitted before have returned, so a call such as `comment_pr` finishes before it. A folder or
  git action that a runner already took can still finish after the end is stored; the run's clean-ups wait for it in
  the work item's queue. The deadline is kept to the millisecond, as the store keeps it. The request carries the time left, and the runner stops the action's git at that deadline. An answer after it, or from a runner that did not take the action, is refused with
  `factory.ErrJobRefused` and stores nothing.
- **Unknown outcome.** An action not answered in time is ended. One that only reads is asked once more; one that
  changes something fails with `engine.ErrOutcomeUnknown`, as it may or may not have been carried out. A merge of a
  spawn whose answer was lost is not asked again: calling `merge_subissue` again reads the work item's branch, answers
  that the sub-issue is merged when it is, and stores the removal of the spawn's worktree when the runner finds it left
  with nothing uncommitted and its branch merged, since the lost answer was the only word of a failed removal.
- **Ended runs.** An action of a run that has ended is refused before it is stored, so a stopped or failed run's late
  work changes no folder; only measuring a merged PR, asked after a work item's end, is taken for an ended run. Its
  request carries a read key of its own for origin (`MeasureRequest.Authorization`), which may fetch only that one
  repo and is held in the gateway's memory only. The engine asks the gateway to end it when the action ends, and it
  ends by itself at its time limit. The runner fetches with it in place of its own key, and the engine never stores it.
- **Clean-ups.** Releasing and removing worktrees and temporary folders and pruning worktree lists are stored in the
  `cleanups` table first and sent as actions without the caller waiting for them, also for an ended run. Each is carried
  out in its work item's queue, after the actions asked before it other than `wait_clone`, and the work item's actions
  asked while it goes wait for it, other than `wait_clone`. One that fails or is not answered is kept with its error and tried again on a later wake, a minute after its
  first failure and twice as long after each further one, up to an hour, without holding up the ticket. One whose
  folder a later run uses again is dropped, except the removal of every run's temporary folder, which is put off to
  its next try while any run is running, as it would remove that run's temporary folder. `Engine.Recover` stores the clean-ups of the runs an earlier process left and sends them once a runner is
  announced. Before the removal of a recovered run's worktree, the runner reads whether the worktree has a branch with
  the work item's prefix checked out, and the engine records the branch as made when it has, so a run stopped between
  making its branch and recording it does not leave every retry refusing the branch; when that read or record fails,
  the worktree stays and the removal is tried again later. A new run's worktree waits for its work item's clean-ups.
