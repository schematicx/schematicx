# The design app

`refs/app.html` is the one design reference. The client in `web/` is compared against it, state by state, in both
themes.

The design app is the old client's fixture app plus Go's own screens (the token sign-in, the work items list and
work item pages, the agent chat and the other screens the old client never had). Its source is `src/`, with `app.html`
as the entry page.

## Rebuild

```
cd design && npm ci && npm run build
```

Vite builds it into `refs/app.html`: one self-contained file with its JS, CSS and fonts inlined, so it opens from disk.
Commit the rebuilt file with the change to `src/`. `npx vite` serves it live while you work on it.

## How it is compared

`web/pixel-diff/check-design.mjs` opens `refs/app.html` and the client's fixture page side by side and compares every
state of `web/pixel-diff/states/app.mjs`; see `web/pixel-diff/README.md`.

`changes/*/BRIEF.md` are the briefs the screens were added with. They are history: the files they name have moved
into `src/` or are gone.
