# Designing a screen

The demo page, `web/fixtures.html`, is the client's own App over a fake server. A new screen is designed there, with
the client's own components and made-up data, and handed over to whoever builds the feature in the engine.

## Start the demo page

```
cd web && npm ci && npm run dev
```

Open `/fixtures.html` on the address Vite prints. `fixtures.html#states` lists every scene and every state, each a link
that opens it, with the clicks and typing a state needs beyond its address. The build the binary embeds leaves the list
out.

## Made-up data and a scene

A screen the engine doesn't serve yet needs data the fake server makes up:

- `web/src/types.ts`: the wire type of the new answer, as the engine would send it.
- `web/src/api.ts`: a method on `Api` and in `createApi` that asks for it (`GET /api/<name>`).
- `web/src/fixtures/sample.ts`: the made-up data.
- `web/src/fixtures/fakeApi.ts`: the answer, as an entry in `fakeServer`'s table (`"GET /api/<name>": { status: 200,
  body: … }`). The fake server refuses any request it has no entry for.
- The screen itself: a component in `web/src/components/`, and its page in `web/src/App.tsx` (a name in `PAGES`, a branch
  in `Page`, a title in `pageTitle`), so `fixtures.html#<page>` shows it.

A scene varies the data, as `?scene=<name>`: add its name to `OldScene` and `OLD_SCENES` in
`web/src/fixtures/oldWorld.ts` (and a case in `withScene`, which `tsc` asks for), then read `old.scenes` in the answer.
Give it the page it changes in `OLD_SCENE_PAGES` in `web/src/fixtures/stateIndex.tsx` (`"<name>": "#<page>"`; `tsc`
asks for that too), so the list at `#states` links the scene to that page.

## A state

Add the screen to `web/pixel-diff/states/app.mjs`: a state with a `name`, its `scene`, its `route` and the `steps` that
reach it, and a target in `targets` for each element a step waits on or clicks. `web/pixel-diff/README.md` has the
step shapes. For example:

```js
{ name: "runners", route: "#runners", expect: "runners-page", steps: [{ goto: "#runners" }, { wait: "runnersPage" }] },
```

The state shows up in the list at `#states`.

## Build the one file

```
npm run build:demo
```

builds the demo page into one file, `web/dist-demo/fixtures.html`, with its scripts, styles and fonts inlined. It opens
from disk (`file://…/fixtures.html#states`) without a server or a network, so it can be sent to anybody.
`node check-demo-file.mjs --file ../dist-demo/fixtures.html --only <state>` in `web/pixel-diff/` checks that the new
state opens from disk with no page error and no request to the network.

## Hand it over

As a branch, or as `git add -N web/ && git diff main -- web/` from the repository's root, with the built
`web/dist-demo/fixtures.html` beside it (`dist-demo/` is not committed). `git add -N` puts new files in the diff. Say which states show the screen, and list what fails (below).

## What must pass, what may fail

`tsc` (`npx tsc -p tsconfig.json --noEmit`) and `npm run build:demo` must pass: without them there is no file to open.

Anything else may be left failing, and the hand-over lists it; whoever builds the feature fixes it. The usual ones:

- the test that every page has a row in the table of pages (`src/App.pageStatus.test.tsx`), and the sidebar's tests
  when the screen gets a sidebar row;
- `src/styles.test.ts`, for colours that aren't theme tokens;
- lint (`npm run lint`), such as an unchecked cast of the answer's JSON;
- missing tests for the new component and answer;
- `make check-design`: the accessibility check on the new state's contrast or labels, and the demo file check when
  the state cannot be reached from `file://` or does not show its `expect` test id.

## Designs never built

Two designs in `design/` were never built in the client: the dialog that starts a work item by hand,
`design/src/components/RunDialog.tsx`, and the page for a new factory, `design/src/components/NewFactoryPage.tsx`. They
can be read at commit `3d251d80`, even once `design/` is gone:

```
git show 3d251d80:design/src/components/RunDialog.tsx
git show 3d251d80:design/src/components/NewFactoryPage.tsx
```
