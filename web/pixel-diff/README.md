# pixel-diff

The client's states on its demo page, and the checks that open the client in each of them: the accessibility check and
the demo file check. `make check-design` runs `check-a11y.mjs`, then `check-demo-file.mjs` (in `make check`, after
`make check-web-unit` and before `web/e2e`). The folder and the target keep their names because CI uses them.

Both checks need the same Chromium for playwright-core (`npx playwright-core install --with-deps chromium`), and both
fail without it unless `PIXEL_DIFF_ALLOW_SKIP=1`, which skips them loudly; that is for a person's own machine only,
never CI or the factory.

## A state

Every state is in `states/app.mjs`. The page opens with no route and the state's `scene` (`?scene=a,b`, which varies
the fixture world), then reaches the state through its `steps`:

- `{ click: target, arg? }` and `{ hover: target, arg? }`
- `{ type: text, into: target }`
- `{ wait: target, arg? }` until it shows, `{ gone: target, arg? }` until none is left
- `{ goto: hash }`

A target is a name in `targets`, a function of the page that returns its locator. `clock` fixes the page's time and
`route` names the state's screen for people. `expect` is the test id of the client's page or part the state shows;
`check-demo-file.mjs` waits for it after the steps.

The demo page lists every scene and every state of `states/app.mjs` at `fixtures.html#states`. A scene's link opens a
page it changes; a state's link opens its scenes in the old world (`world=old`, as the checks open it) at its last
`goto`, with the clicks and typing after that next to it. `check-demo-file.mjs` reaches each state from its link.
`fixtures.html?index=1` adds a link to the list in a corner. Only the dev server and `npm run build:demo` carry the
list: the build in `web/dist`, which the binary embeds, leaves it out.

## Workers

Each check runs its states on several pages of one browser at once: `--workers <n>` sets how many, and by default it
follows the machine's cores (`os.availableParallelism()`, at most one per checked page). The results are kept in the
order of one worker, dark states then light, so every run prints the same lines in the same order whatever the count.

## The accessibility check

```
node check-a11y.mjs [--only <state,...>] [--workers <n>]
```

runs [axe](https://github.com/dequelabs/axe-core) through `@axe-core/playwright` on the live client in every state, in
dark and light, after the state's steps, on a fixed viewport, clock and timezone. A violation of impact `serious` or
`critical` fails the check with one line per node, `FAIL <theme> <state> <rule id> <node target> <help URL>`;
`moderate` and `minor` ones do not count. A state whose page cannot be checked fails with `FAIL <theme> <state>
<error>`. Without a Chromium it fails, unless `PIXEL_DIFF_ALLOW_SKIP=1` lets it skip loudly.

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
somebody. Without a Chromium it fails, unless `PIXEL_DIFF_ALLOW_SKIP=1` lets it skip loudly.
