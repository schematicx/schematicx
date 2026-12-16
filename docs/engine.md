# Engine

How the engine takes a work item through its factory. The station fields are in [definition.md](definition.md); where
the two differ, this file describes what the engine does.

## Running a station

Each time a work item enters a station is one visit, and each visit is one agent: one run, with its own `claude -p`
process and its own entries. A visit's agent has a number, 1, 2, … per station on the work item, so a work item sent
back to `build` a second time gets `build`'s agent 2.

A new work item's first visit starts when a working slot is free (`max_working` in the config). A visit queued by a move
waits for a slot the same way, oldest work item first, so moving on never jumps ahead of other work items' runs.

The agent works in a git worktree under `<home>/worktrees/<ref>` on the work item's branch `schematicx/<ref>`. The first
visit makes the branch from the clone's HEAD; every later visit, at any station, checks the same branch out again, so
it starts from the commits the earlier visits' agents made. The worktree is removed when the run ends; the branch
stays.

A failed run can be retried from the work item's page. The retry is the same agent again: a new run at the same station
with the same number, on the same branch.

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

The work item's event stream sends the done entry, then `{"type":"moved","seq":n,"station":"review","number":1}` for a
move, and stays open for the next visit's entries. It ends after the status `done` at `end`, or `failed`.
