# pixel-diff

Compares the client against the design app, `design/refs/app.html`, by screenshots.

## A state

Every state is in `states/app.mjs`. Both pages open with no route and the state's `scene` (`?scene=a,b`, which varies
the fixture world), then reach the state through its `steps`:

- `{ click: target, arg? }` and `{ hover: target, arg? }`
- `{ type: text, into: target }`
- `{ wait: target, arg? }` until it shows, `{ gone: target, arg? }` until none is left
- `{ goto: hash }`

A target is a name in `targets`, a function of the page that returns its locator. Both pages are fixture pages of the
same shape, so one selector serves both. `clock` fixes the page's time, `exempt` names targets left out of the
compare, and `route` names the state's screen for people. `expect` is the test id of the client's page or part the
state shows; the compare does not use either, and `check-demo-file.mjs` waits for `expect` after the steps.

The demo page lists every scene and every state of `states/app.mjs` at `fixtures.html#states`. A scene's link opens a
page it changes; a state's link opens its scenes in the old world (`world=old`, as the checks open it) at its last
`goto`, with the clicks and typing after that next to it. `check-demo-file.mjs` reaches each state from its link.
`fixtures.html?index=1` adds a link to the list in a corner, which the compare leaves off. Only the dev server and
`npm run build:demo` carry the list: the build in `web/dist`, which the binary embeds, leaves it out.

## The compare

```
node check-design.mjs [--out <dir>] [--workers <n>]
```

compares every state in dark and light and fails when a state's mismatch is above its limit: `MAX_MISMATCH`, or its
entry in `KNOWN_DRIFT` with the reason it differs. `node compare.mjs --reference ../../design/refs/app.html --only
<state>` compares a few states while you work. `make check-design` runs `check-design.mjs`, then `check-a11y.mjs`,
then `check-demo-file.mjs` (in `make check`, after `make check-web-unit` and before `web/e2e`); all three need the same
Chromium for playwright-core (`npx playwright-core install --with-deps chromium`), and all three fail without it unless
`PIXEL_DIFF_ALLOW_SKIP=1`, which skips them loudly.

The compare runs its states on several pairs of pages of one browser at once: `--workers <n>`, on `compare.mjs` or
passed through by `check-design.mjs`, sets how many, and by default it follows the machine's cores
(`os.availableParallelism()`, at most one per compared state). Every state measures what it measures on one worker,
and `results.json`, the JSON on stdout and the per-state lines keep the order of one worker, dark states then light. A
state whose page cannot be driven reports its error as its own FAIL line and fails the run, while the other states
still report.

## The accessibility check

```
node check-a11y.mjs [--only <state,...>] [--workers <n>]
```

runs [axe](https://github.com/dequelabs/axe-core) through `@axe-core/playwright` on the live client in every state, in
dark and light, after the state's steps, with the compare's viewport, clock and timezone. Only the live client is
checked, never the design reference. A violation of impact `serious` or `critical` fails the check with one line per
node, `FAIL <theme> <state> <rule id> <node target> <help URL>`; `moderate` and `minor` ones do not count. A state whose
page cannot be checked fails with `FAIL <theme> <state> <error>`. Without a Chromium it fails, unless
`PIXEL_DIFF_ALLOW_SKIP=1` lets it skip loudly.

The states run on several pages of one browser at once: `--workers <n>` sets how many, and by default it follows the
machine's cores (`os.availableParallelism()`, at most one per checked page). The results are kept in the order of one
worker, dark states then light, so every run prints the same lines in the same order whatever the count.

A node that is right as it is goes in `A11Y_EXCLUSIONS` in `check-a11y.mjs` as `{ rule, target, states?, reason }`:
`target` is the node's axe target selector as the FAIL line prints it, matched exactly, `states` limits the entry to
those states, and `reason` is one line on why the node is fine. Every entry needs a target and a reason, so a whole
rule can never be turned off; an entry without them, or naming a state the set lacks, stops the check with exit 2.

## The demo file check

```
node check-demo-file.mjs [--file <path>] [--only <state,...>] [--workers <n>]
```

runs `npm run build:demo` in `web/`, which builds the demo page (`web/fixtures.html`) through `web/vite.demo.config.ts`
into one self-contained `web/dist-demo/fixtures.html`, with its scripts, styles and fonts inlined, and fails when
anything else lands beside it. `--file` checks a file already built instead. It then opens the file over `file://` in
every state, in dark and light, and plays the state's steps. Every request whose URL is not `file:` or `data:` is
blocked, and a state fails with `FAIL <theme> <state> <reason>` on such a request, on a page error or on a step that
cannot be played, so the page stays something you can open from disk without a server or a network and send to
somebody. Without a Chromium it fails, unless `PIXEL_DIFF_ALLOW_SKIP=1` lets it skip loudly. `--workers <n>` works as
for the accessibility check, and the FAIL lines keep the order of one worker.
