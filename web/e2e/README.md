# e2e

A small [@playwright/test](https://playwright.dev/docs/test-intro) suite that opens the client against the real
engine: the `schematicx` binary, built from this tree, with the client embedded, on a seeded database. It answers one
question: **does each page work with the real engine?** Everything else (layout, states, edge cases) belongs in the
client's unit tests, the demo page's states and their checks, or the Go tests.

## Rules

- **60 s.** `globalTimeout` is 60 s for the whole suite, not counting the `go build` that `run.mjs` does first. The
  answer to a slow suite is removing or simplifying a test, never raising the limit.
- **No retries, no fixed waits.** `retries: 0`. Wait with web-first `expect(locator)` or `expect.poll`, never
  `waitForTimeout` or a sleep. A flaky test is fixed or removed.
- **No screenshot compares.** e2e takes no screenshots, and `web/pixel-diff` no longer compares any.
- **Chromium only.** One project, on the same Chromium as `web/pixel-diff`: `@playwright/test` is pinned to exactly the
  `playwright-core` version in `web/pixel-diff/package.json`, so nothing more is downloaded. Move both together.
- **One test per page.** A new page gets one test: the thinnest path that shows it works end to end with real data.
  Any further test needs a reason in its PR. `many-tabs.spec.mjs` is one: a browser gives one address six HTTP/1.1
  connections, so it checks that hidden tabs hold none of them and a front tab's pages still load.
- **No GitHub, no agents.** The engine runs with `GITHUB_TOKEN=not-a-real-token`, a closed local port as
  `HTTPS_PROXY`/`HTTP_PROXY`, and a fake `claude` first on `PATH` that leaves a marker file; the run fails when the
  marker exists. Seed only work items the engine never picks up: ended, failed waiting for Retry, or waiting for a
  person.
- **A title names its page.** Each title starts with the page (`Floor: Given …`), so a failure on CI names the page
  and, from the failed `expect`, what was expected on it.
- **No browser errors.** The `page` fixture in `fixtures.mjs` fails a test on any `console` error or uncaught
  exception in the page, checked after the test body.

## How it fits together

- `run.mjs` checks that Chromium is installed, builds the binary into a temporary folder, passes its path as
  `SCHEMATICX_E2E_BINARY` and runs `playwright test`. Without Chromium it fails; with `PIXEL_DIFF_ALLOW_SKIP=1` (a
  person's own machine only, never CI or the factory) it says loudly that the suite did NOT run and exits 0.
- `engine.mjs` is the global setup: it makes a temporary home with `schematicx init`, seeds it, starts
  `schematicx start` once for the whole suite on a free port and stops it afterwards. A start that prints no address
  within 15 s fails with the engine's stderr, and a stop that SIGTERM doesn't end within 3 s ends with SIGKILL, so no
  engine outlives the run. `engine.test.mjs` (`node --test`, run by `make check-web-e2e` before the suite) checks that.
- `seed.mjs` holds the repo and database seed, and `seeded`, what the tests expect from it. Extend it for a new page.
- `fixtures.mjs` gives each test `engine` (address and token), `page` (watched for errors) and `signedIn` (`page`
  after pasting the token).

## Running it

`make check-web-e2e` (part of `make check-web` and `make check`) runs it after the client build. On its own, with `web/dist` built (`cd web && npm run build`):

```sh
cd web/e2e
npm ci
node run.mjs                     # the whole suite
node run.mjs metrics.spec.mjs    # arguments go to playwright test
```

Chromium comes from `cd web/pixel-diff && npx playwright-core install --with-deps chromium`, or from
`PLAYWRIGHT_BROWSERS_PATH`.

## A trace of a failed test

Each failing test keeps a `trace.zip` in `test-results/`. Open it with:

```sh
cd web/e2e
npx playwright show-trace test-results/<test>/trace.zip
```

When a Playwright smoke test fails on CI, the run's page lists an `e2e-traces` artifact under Artifacts. Download and
extract it, then open a trace from the extracted folder with `npx playwright show-trace test-results/<test>/trace.zip`.
