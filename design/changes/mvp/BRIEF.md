# MVP design

The first real design version. It replaces the sample page with the MVP's screens: the token page, the Work items list, a work item's page and its agent's chat page. Work starts from labelled GitHub issues; there is no manual Run.

**Source:** the approved Claude Design export of the MVP prompt (TypeScript, React 19, plain CSS with custom properties, no UI library). Its `src/` is copied here as it was, apart from the changes listed under "Changed from the export".

**Build and check:**

```
npm ci
npx playwright install chromium     # once per machine: npm ci doesn't fetch the browser
npm run check                            # vite build into refs/app.html, then a screenshot per route
node tools/compare.mjs main changes/mvp  # report.html beside this file
```

## Routes

All 18 named states are in `routes.json`, with what each shows. The same list is `ROUTES` in `src/router.ts`. The router reads `#<page>[/<id>][/key=value...]`; a segment without `=` is the work item id or a flag (`empty`, `github-error`, `offline`). Every interactive element and every state's main element has a `data-testid`, so no test ids or states had to be added.

## Changed from the export

- **Theme and fonts are the client's own.** `src/styles/theme.css` and `src/fonts/` are copied unchanged from the old repo's `web/src/styles/theme.css` and `web/src/fonts/` at tag `stable-137`. The export bundled the client's narrower *Geist List* files (matched by checksum) and its own token block; with the client's files, pixel-diff against `web/` compares like with like. The client's theme also brings its base rules (`button { all: unset }`, link underline), which is how the components will render once they're in `web/`.
- **New token names live in `src/styles/mvp-tokens.css`.** The design uses 16 names the client's theme doesn't have. Where the client has the same value under another name the new name points at it (`--hair-soft` → `--line-soft`, `--on-button` → `--on-accent`, `--tint-run`/`--tint-done`/`--tint-fail` → `--tint-c`/`--tint-g`/`--tint-r`, `--issue-open` → `--pr-open`); the rest carry the export's values. Dark only: the light values are for the client issue to add.
- **One name clashed: `--run-ring`.** The export used it for the running dot's still 3px ring (alpha 0.22); the client uses it for the pulse (alpha 0.55). The still ring is now `--run-halo`, and the pulse keyframes use the client's `--run-ring` and `--run-ring-off`, so the export's `--run-pulse` names are gone.
- **`app.html` loads `src/main.tsx`.** Vite builds TypeScript as it is; this folder doesn't type-check it (no `typescript` here). The client's `tsc` does once the components are copied.

Against the export as it came, the theme swap moves 0.07–2.24% of pixels per route, all text width from the wider Geist build.

## Decisions the design makes

These are the export's own, from its README; the factory follows them in the client.

- **Token page:** the approved direction, carried over: logo, SCHEMATICX wordmark, centred field, Continue and the help line, no card.
- **Sidebar:** the logo, a divider and "Schematicx", then the Work items tab. No search box and no account row, so no Sign out.
- **Page bar:** Work items has no button; work only starts from issues.
- **List rows:** the issue number in grey, then the title; no work item ids. Done items use the grey check ring and a dimmed title.
- **Filters:** only a search field, by title, with a count on the right.
- **Empty state:** "No work items yet", then how to start one: add the label `ready` to an open issue in one of the served repositories, named. It shows up within a minute.
- **GitHub error:** a red line between the search field and the list, not a page banner, so it stays apart from the offline banner.
- **Two pages per work item:** its own page and its agent's chat page; both breadcrumbs lead back.
- **Work item page:** the status banner (running, finished, or failed with Retry), a Timeline with the single agent row, and an Issue section linking to GitHub.
- **Chat page:** the station is the title, with the repository and issue number (linked) and the status under it. No reply box.
- **The issue as the first message,** in the message box, with a small label (issue number, label, time) above its title.
- **Tool calls:** compact mono rows (Read, Edit, Bash…), each with a check, running or failed mark and a short result, capped at the messages' 640px width. The client's chat shows no tool calls today.
- **Outcome:** a Done or Failed box in the message-box style; Failed is outlined in red with the red Retry pill. Retry is on both pages.
- **Long output:** shown scrolled mid-run, with a Latest ↓ button.
- **Offline banner:** a neutral strip under the top bar, not red, because the page still works by polling.
- **Brand colours:** the logo and wordmark keep their fixed colours (`#EDEEF0` and teal `#3CF0CB`) in `Brand.tsx`, outside the theme.

## For the client issue

Copy `src/components/` and `src/data/types.ts` into `web/src/` at the same relative paths, so the components' type imports from `../data/types` resolve, and wire them to the API; the props already separate state and data from the components. The sample data in `src/data/sample.ts` stays here, or seeds the client's fixtures page. Only the listed states have detail data: rows such as `w-14` open the not-found page in the design. Add `mvp-tokens.css`'s names to the client's `theme.css`, in both themes, and drop the file.
