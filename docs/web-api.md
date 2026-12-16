# Web API

What the client reads to show a work item and its agents. The wire types are in `web/src/types.ts`; every path below
needs a session, and times are UTC RFC 3339.

## The page

A work item's page shows one Timeline row per agent: each visit to a station is one agent, numbered 1, 2, … per station
(see [engine.md](engine.md)). Each row opens that agent's chat page, the agent thread: its run's entries, oldest first.

`GET /api/work-items/{id}` answers the work item with:

- `run`: the current agent's run, the latest run of the work item, with its entries.
- `agents`: `[{ station, number, status, startedAt, endedAt?, outcome?, short? }]`, one per agent, in the order the
  agents first started. Each is at the state of its latest run, so a retried agent appears once, with its retry's
  status. A queued run shows `running`. `endedAt` is there once the run ended; `outcome` and `short`, what the agent
  handed in through `finish`, only on a done agent, and `outcome` only at a station with more than one exit.

A work item without a run yet answers one running agent at its station, number 1, started when it was admitted.

## The agent thread

`GET /api/work-items/{id}/agents/{station}/{number}` answers that agent's latest run in the shape of `run` above:
`{ startedAt, endedAt?, elapsedSeconds, failureReason?, entries }`. An unknown work item, station or number, or a
number that is not a positive integer, answers 404 `{ "error": "no such agent" }`.

The current agent's thread grows live through `GET /api/work-items/{id}/events`; an earlier agent's thread has ended
and is read once.
