# Runner API

A runner reaches the engine only over HTTP, and the runner always makes the call. So a runner works behind a
firewall, and the engine needs no address for it. The program's own runner (`runner.Local` in `schematicx start`)
uses the same API. It reaches it through `runner.Client` on the server's own listener address, so there is one way to
reach the engine.

The engine side is `httpapi.RunnerAPI` (`internal/httpapi/runner.go`). The client is `runner.Client`
(`internal/runner/client.go`). The bodies are defined in `internal/runner/protocol.go`.

## Endpoints

Every endpoint is a `POST` under `/runner/v1/` with a JSON body. Every body names its `holder`, the runner making the
call.

| Path | Body | Answer |
| --- | --- | --- |
| `announce` | `{"holder", "places", "unavailable", "protocol"}` | 204 |
| `jobs/take` | `{"holder"}` | 200 `{"job", "request"}`, or 204 when no job came |
| `jobs/{id}/extend` | `{"holder"}` | 200 `{"extended", "until", "stop"}` |
| `jobs/{id}/reports` | `{"holder", "number", "outputs", "session", "end"}` | 200 `{"stored", "expected", "stop"}` |
| `actions/take` | `{"holder"}` | 200 `{"job", "request"}`, or 204 when no action came |
| `actions/{id}/answer` | `{"holder", "answer"}` | 204 |

The announcement gives these fields:

- `places`: how many runs the runner works for at once.
- `unavailable`: for each provider whose program the runner cannot start, the reason.
- `protocol`: the protocol version the runner speaks.

The data inside the bodies is a turn's request, its outputs, its end and its stop, and an action's request and
answer. It uses encoding/json's default shape, keyed by the Go field names of `runner.TurnRequest`, `runner.Output`,
`runner.TurnEnd`, `runner.TurnStop`, `runner.ActionRequest` and `runner.ActionAnswer`. The engine already stores turn
requests and action answers in this shape. Renaming one of those fields changes the protocol.

The meaning of each call is that of the matching `runner.Jobs` method. Reports of a job are numbered from 1, and the
last one carries the turn's end. A report the engine stored before answers `"stored": false, "expected": 0`, which
confirms it. A report that comes too early answers the number the job waits for. The runner sends again from that
number.

## Held takes

A take waits for a job or an action for up to 25 seconds (`RunnerAPI.HoldFor`), then answers 204. The client asks
again at once. An extension waits up to a third of the job's lease for the turn to be stopped, and answers the stop
once it is.

## Key

`schematicx start` makes a random key when it starts (crypto/rand) and gives it to its own runner in memory. Every call
carries the key as `Authorization: Bearer <key>`. The engine compares it in constant time. A missing or wrong key
answers 401. The engine logs the method, path and remote address of the refused call, never the header or the key.

## Protocol version

Every call carries the runner's protocol version in the `Schematicx-Runner-Protocol` header
(`runner.ProtocolVersion`). A call whose version is missing or older than the oldest the engine speaks
(`runner.OldestProtocolVersion`) answers 426 Upgrade Required with
`{"error": "...", "needed": <oldest version>}`. The engine refuses the call before it reaches the engine: such a runner
cannot announce itself or take a job or an action.

## Bodies

An announcement, a take and an extension may be up to 64 KiB. A report or an answer may be up to 64 MiB
(`RunnerAPI.MaxBody`), since it may carry a diff or a design file. Refusals:

- A larger body answers 413.
- A body that is not one JSON object, has an unknown field or names no holder answers 400.
- A path whose job id is not a positive number answers 400.

A refused body touches only its own call: nothing in the engine changes, and other runs go on.

## Error statuses

| Status | Meaning | The client |
| --- | --- | --- |
| 401 | the key is missing or wrong | fails the call |
| 426 | the runner's protocol is too old | fails the call |
| 400, 413 | the body is refused | fails the call |
| 409 | the engine refused the job (`factory.ErrJobRefused`), with the reason as `{"error"}` | fails the call with an error that `errors.Is` reports as `factory.ErrJobRefused` |
| 5xx | the engine failed | sends the call again |

Every refusal but 426 has the body `{"error": "..."}`.

## The client's retries

`runner.Client` sends a call again after a transient failure, waiting longer each time. Transient failures are a
dropped connection, a timeout of one try (`CallTimeout`, a minute by default) and a 5xx answer. The first wait is
100 ms (`RetryWait`), and each later wait doubles, up to 5 s. The client keeps trying until the call is answered or
the call's context ends.

A report is sent again with the same number until the engine answers. So when the engine stored the report but its
answer was lost, the engine answers "stored before" and confirms it. Local's reports then go on from the first report
the engine has not confirmed.

The engine gives a job or an action to one runner only. If the answer to a take is lost after the engine gave the job,
nobody else gets the job. A lost job ends when its lease lapses. A lost action ends at its deadline.
