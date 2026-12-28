# Runner

How the engine hands agents' turns to runners. [engine.md](engine.md) describes the rest of the engine.

## Runners and places

A runner announces itself with `Engine.Announce`: its holder name and how many runs it works for at once, its places.
`runner.Local` announces itself as it starts, before it takes a job; `cmd/schematicx/start.go` gives it `max_working`
places. A later announcement of the same holder replaces its places, and every announcement wakes the engine. A run
starts only while some runner has a place no run holds; with no runner announced, waiting work starts nothing and stays
waiting. A starting run takes a place on the runner with the most free places, the first by name among equal ones, and
holds it from its start to its end, so a run waiting for a reply or for its spawns holds none. Each of its turns' jobs
goes to that runner only: `Engine.TakeJob` gives a holder only the jobs of runs holding its places. The places live in
the engine's memory, so after a restart each runner announces itself again.

## Jobs and reports

The engine starts no agent's turn itself: it stores each turn as a job, a row of `jobs` holding the turn's
`runner.TurnRequest` as JSON, and waits for a runner to take it and report how it went. `runner.Local`
(`internal/runner/jobs.go`) is the program's own runner, started with the engine in `cmd/schematicx/start.go`; it takes
jobs through `Engine.TakeJob` as the holder `local`, which waits until a turn of a run holding one of its places has a
job no runner took, gives the oldest, and records the holder and a lease. The runner starts the turn with `runner.Work.Start`, many at once,
and ends it when the answer to one of its extensions or reports carries the job's stop.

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
nothing. `Store.LapsedJobs` lists the taken jobs whose lease has passed. Lease ends are stored to the millisecond.

The runner sends the turn's output back through `Engine.ReportJob` as reports numbered from 1: one for each line's
outputs, with the session named so far, and a last one carrying the turn's end. Each report is stored in one write: its
entries as the run's entries, published as they are, the session once, and its number as the job's last report; the last
report also ends the job, and the waiting turn goes on with its end. A report whose number was stored already is
answered as confirmed and stores nothing, so one sent twice is stored once. One that skips a number is refused with the
number the job waits for, and the runner sends again from there. A new report from a runner that is not the job's
holder, or on a job that has ended, is refused with `factory.ErrJobRefused` and stores nothing. A failing store fails
the report and the run, and the runner stops the turn.

A turn whose job no runner took when the turn is stopped ends the job untaken and starts no agent. A job no turn waits
on, as one left from before a restart, is ended when a runner would take it.
