# Runner API

A runner reaches the engine only over HTTP, and the runner always makes the call. So a runner works behind a
firewall, and the engine needs no address for it. The program's own runner (`runner.Local` in `schematicx start`)
uses the same API. It reaches it through `runner.Client` on the server's own listener address, so there is one way to
reach the engine.

A runner of its own reaches the API through `schematicx gateway start` ([gateway.md](gateway.md)), which passes
`/runner/v1/` and the agents' `/mcp/` calls on to the engine unchanged and serves its copies of the repos at the same
address, under `/git/`, so a runner fetches its code from and hands its commits in to the one address. `schematicx
start` serves the copies at the engine's address instead. A request under `/git/` needs a granted run's key, or for
a fetch the runner's own or a live read grant's for that repo, as the gateway asks.

The engine side is `httpapi.RunnerAPI` (`internal/httpapi/runner.go`). The client is `runner.Client`
(`internal/runner/client.go`). The bodies are defined in `internal/runner/protocol.go`.

## Endpoints

Every endpoint is a `POST` under `/runner/v1/` with a JSON body. Every body names its `holder`, the runner making the
call.

| Path | Body | Answer |
| --- | --- | --- |
| `announce` | `{"holder", "places", "unavailable", "draining", "session", "protocol"}` | 204 |
| `places` | `{"holder"}` | 200 `{"held"}` |
| `jobs/take` | `{"holder", "session", "take"}` | 200 `{"job", "request"}`, 204 when no job came, or 410 when the take has ended |
| `jobs/{id}/extend` | `{"holder"}` | 200 `{"extended", "until", "stop"}` |
| `jobs/{id}/reports` | `{"holder", "number", "outputs", "session", "end"}` | 200 `{"stored", "expected", "stop"}` |
| `actions/take` | `{"holder", "session", "take"}` | 200 `{"job", "request"}`, 204 when no action came, or 410 when the take has ended |
| `actions/{id}/answer` | `{"holder", "answer"}` | 204 |

The announcement gives these fields:

- `places`: how many runs the runner works for at once, at least 1.
- `unavailable`: for each provider whose program the runner cannot start, the reason.
- `draining`: `true` while the runner is going away: it takes no new run's place, while the runs holding its places
  keep them until they end. Left out, it is `false`.
- `session`: a name the runner picks at each start. Once a session announced itself draining, the engine ignores its
  announcements without draining, which can only be earlier ones that arrived late; a new start ends the drain.
- `protocol`: the protocol version the runner speaks.

`places` answers `held`, how many runs hold a place on the runner, counting each clean-up of a run's folders still
under way there as one, so a draining runner learns when none does and it may exit.

The data inside the bodies is a turn's request, its outputs, its end and its stop, and an action's request and
answer. It uses encoding/json's default shape, keyed by the Go field names of `runner.TurnRequest`, `runner.Output`,
`runner.TurnEnd`, `runner.TurnStop`, `runner.ActionRequest` and `runner.ActionAnswer`. The engine already stores turn
requests and action answers in this shape. Renaming one of those fields changes the protocol.

The meaning of each call is that of the matching `runner.Jobs` method. Reports of a job are numbered from 1, and the
last one carries the turn's end. A report the engine stored before answers `"stored": false, "expected": 0`, which
confirms it. A report that comes too early answers the number the job waits for. The runner sends again from that
number.

## Held takes

A take waits for a job or an action for up to 10 seconds (`RunnerAPI.HoldFor`), then answers 204. The client asks
again at once. An extension waits up to a third of the job's lease for the turn to be stopped, and answers the stop
once it is. One try of a take or an extension may take 15 s (`Client.HeldTimeout`). So a take whose answer stalls
after the engine gave it a job is sent again well inside the job's lease of 30 s, which starts when the job is given.

A take carries a `session`, a random name the client makes once, and a `take` number. The client numbers its takes
from 1, one above the last for each new take, and keeps the number while it sends that take again. The engine keeps,
for each holder and kind of take:

- the session and the highest take number it saw in it. A take numbered below it, or of a session that ended, is a
  stale copy no runner waits on: it answers 410 and is given nothing. A new session ends the one before it, and the
  engine remembers every session that ended, for each holder and kind of take, as long as the process runs.
- the last take that was given a job or an action. When that take comes again, its answer was lost: the engine gives
  the same job or action again while it lasts (`Engine.RetakeJob`, `Engine.RetakeAction`). A job given again has its
  lease renewed. An action given again carries the time left until its original deadline. A job whose lease passed, or
  an action that ended or whose deadline passed, is not given again, nor is a job whose runner has since announced
  its provider unavailable, which ends the job and fails its run with the runner's reason. A take number stays bound
  to what it was given, so such a take answers 410 and claims nothing else.

A take that answers 410 has ended. The client takes a new number and sends the take again after a wait that grows
with each 410 in a row, as after a failure on the way, so a client whose session a newer one ended does not ask
without pause.

A job or an action claimed as its take's call ended, because the runner hung up or shut down, is given back untaken,
so it is not held for no one until its lease or deadline passes. The client reads an answer that came even when its
call's context ended meanwhile.

The takes of one holder and kind are served one at a time: a take sent again while the first is still held waits for
it. The answer is written after the next take may be served, so an answer that stalls on its way holds up no other.

## Key

`schematicx start` makes a random key when it starts (crypto/rand) and gives it to its own runner in memory.
`schematicx engine start` runs no runner of its own and takes the key from the environment variable
`SCHEMATICX_RUNNER_KEY`; it refuses to start, with exit 1, while the variable is empty or unset. It is the key the
gateway takes the engine's board of gateway jobs with too, so the three programs share one key. Every call
carries the key as `Authorization: Bearer <key>`. The engine compares it in constant time. A missing or wrong key
answers 401. The engine logs the method, path and remote address of the refused call, never the header or the key.
A draining runner whose key is refused ends its drain at once rather than waiting for the engine.

## Protocol version

Every call carries the runner's protocol version in the `Schematicx-Runner-Protocol` header
(`runner.ProtocolVersion`). A call whose version is missing or older than the oldest the engine speaks
(`runner.OldestProtocolVersion`) answers 426 Upgrade Required with
`{"error": "...", "needed": <oldest version>}`. The engine refuses the call before it reaches the engine: such a runner
cannot announce itself or take a job or an action.

`draining` and `places` came within version 1: a runner that sends neither is read as before, never draining, so the
version stays.

Every answer to a call with the right key carries the engine's own version in the same header. An engine of version 1
sends no such header.

Version 2 added the output kind `runner.Answer`, and a tool call's `ID`, `Input`, `InputCut`, `Output`, `OutputCut` and
`Waiting`. An engine of version 2 still takes the calls of a runner of version 1, which sends none of them. An engine
of version 1 would refuse a report that holds one, so `runner.Client` leaves them out of its reports while the engine's
last answer named no version or an older one. The runs go on, so the engine and its runners may be updated in either
order. Until the engine is updated, it stores each call as it started, in state `ok`, and never its answer or failure.

## Bodies

An announcement, a take, an extension and a question of the places held may be up to 64 KiB. A report or an answer
may be up to 64 MiB (`RunnerAPI.MaxBody`), since it may carry a diff or a design file. Refusals:

- A larger body answers 413.
- A body that is not one JSON object, has an unknown field or one of the wrong type (such as a `draining` that is not
  `true` or `false`) or names no holder answers 400. So does an announcement of fewer than 1 place, a take without a session or numbered below 1, a report numbered below 1 and an answer without
  an `answer` or with `null`.
- A path whose job id is not a positive number answers 400.

A refused body touches only its own call: nothing in the engine changes, and other runs go on.

## Error statuses

| Status | Meaning | The client |
| --- | --- | --- |
| 401 with the error `the runner key is missing or wrong` | the key is missing or wrong | fails the call with an error that `errors.Is` reports as `runner.ErrWrongKey` and `runner.ErrCallRefused`; a draining runner ends its drain on it |
| any other 401 | not the engine's: a proxy on the way refused the call | fails the call with an error that `errors.Is` reports as `runner.ErrCallRefused` only; a draining runner goes on trying |
| 426 | the runner's protocol is too old | fails the call |
| 400, 413 | the body is refused | fails the call with an error that `errors.Is` reports as `runner.ErrCallRefused` |
| 409 | the engine refused the job (`factory.ErrJobRefused`), with the reason as `{"error"}` | fails the call with an error that `errors.Is` reports as `factory.ErrJobRefused` |
| 503 | with `Schematicx-Not-Taken: stopping` (`factory.NotTakenHeader`): the engine is stopping and did not take the call, also on a job it left to its runner (`factory.ErrJobDetached`) | sends the call again |
| 5xx | the engine failed | sends the call again |

Every refusal but 426 has the body `{"error": "..."}`.

While the engine recovers at its start (`Engine.Recover`), every call waits, so a call on a job a runner took before
the restart is not refused before the job is restored. A call whose context ends first is answered 503.

## The client's retries

`runner.Client` sends a call again after a transient failure, waiting longer each time. Transient failures are a
dropped connection, a timeout of one try (`CallTimeout`, a minute by default; `HeldTimeout`, 15 s by default, for a
take or an extension, so a try whose answer never comes is sent again well before the lease ends) and a 5xx answer. The first wait is
100 ms (`RetryWait`), and each later wait doubles, up to 5 s. The client keeps trying until the call is answered or
the call's context ends.

A report is sent again with the same number until the engine answers. So when the engine stored the report but its
answer was lost, the engine answers "stored before" and confirms it. Local's reports then go on from the first report
the engine has not confirmed.

When the engine refuses a report as a call (400 or 413), sending it again gets the same answer. Local then sends, with
the refused report's number, the turn's end failing with that refusal instead, so the run fails at once with it.

Once Local's context has ended, a turn's reports together, then its end, and each action's answer it still sends may
each take `ShutdownReportLimit` (5 s by default), so one the engine never answers does not hold up the shutdown.

A turn's end has `TimedOut` set when the runner ended the program at the turn's `TimeLimit`, counted from when it
took the job. The engine gives each turn's job, when taken and taken again, the time left until the run's deadline and
an extension's wait (10 s by default), and no more than the station's limit, so the runner stops a turn soon after the
run's deadline also while the engine is away. The engine still reads a time-limit stop from its own deadline.
