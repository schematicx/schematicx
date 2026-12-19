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
compare, and `route` and `expect` name the state's screen for people; the compare does not use them.

## The compare

```
node check-design.mjs [--out <dir>]
```

compares every state in dark and light and fails when a state's mismatch is above its limit: `MAX_MISMATCH`, or its
entry in `KNOWN_DRIFT` with the reason it differs. `node compare.mjs --reference ../../design/refs/app.html --only
<state>` compares a few states while you work. `make check` runs `check-design.mjs`; it needs a Chromium for
playwright-core (`npx playwright-core install --with-deps chromium`).
