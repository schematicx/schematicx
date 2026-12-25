# Allow page design

Adds the page the browser shows when Claude Code asks to connect to the factory over MCP. The factory is getting an MCP endpoint, so one Claude Code session can look after every floor. It connects the standard MCP way, with OAuth: you add the factory's MCP address in Claude Code, your browser opens the factory, you sign in if needed, and you approve the connection here. Claude Code then works with the permissions you chose until the connection expires or you revoke it.

The page sits where the token sign-in sits in the flow and is its sibling: the same logo and wordmark, the same centred column, in dark and light.

**Source:** new. `src/components/AllowCard.tsx`, `src/lib/allow.ts` and `src/styles/allow.css` (imported in `src/styles.css`); the route is in `src/fixtures/main.tsx`.

**Build and check:** `cd design && npm ci && npm run build`, as `design/README.md` says. The page adds no state to `web/pixel-diff/states/app.mjs` yet (see "For the client issue"), so the 236 existing states compare exactly as before.

## What the page shows

From the top:

- **Heading:** "Authorize Claude Code", then "Grant access to this factory", then "Redirects to `http://localhost:53682/callback`". The app's name is the one Claude Code sends; the redirect is the client's registered `redirect_uri`, which the MCP security guidance asks the consent page to show.
- **Name:** an editable field, "Claude on my laptop" in the fixture, with "Shown in work item history next to everything it does."
- **Access level:** three cards to pick one from.
  - **Read only:** `factory_status`, `list_work_items`, `get_work_item`, `read_run`, `activity`.
  - **Read and write:** Read only plus `retry`, `reply`, `stop_run`, `pause`, `resume`, `refresh_issue`. The card's text says it can pause and resume the whole factory.
  - **Full access:** Read and write plus the three overrides, `end_work_item`, `grant_review_round` and `accept_head`. The card's text says it can pause and resume the whole factory, names the overrides and says each works only in the case it names.
- **Advanced:** a card that folds out to one field holding the picked permissions as chips. Each chip has a × to remove it; "+ Add" opens a list of the permissions not in the field, grouped Read, Write and Overrides, each with its one-line description, and for an override its condition. Editing the field by hand clears the picked level, unless the result is exactly one level's set, which picks that level again.
- **Expires:** four buttons, 1, 7, 30 and 90 days, 30 picked, and Custom, which opens a box for a number of days (1 to 365). The end date is next to the heading and updates as you choose.
- **Deny** and **Allow.** Allow says what it grants: "Allow read only", "Allow read and write", "Allow full access", or "Allow 8 permissions" after a hand edit. It is disabled while nothing is picked.

The overrides are never picked up by accident: only Full access or adding one by hand puts them in.

The tools, their descriptions and the override conditions are in `ALLOW_TOOLS` in `src/lib/allow.ts`; the levels are `LEVELS` there.

## States

Each state is `#allow/state=<name>`, and `#allow` alone is `none`. They render on the fixture world's clock, 2 Nov 2026 14:00 UTC, so 30 days ends on 2 Dec. The theme is the app's appearance (`factoryAppearance` in local storage), as on the token page, so every state is drawn in dark and light the same way.

| Name | Hash | Shows |
| --- | --- | --- |
| `none` | `#allow` | Nothing picked, Advanced folded, 30 days. Allow is disabled, with "Pick an access level to allow." under it. |
| `read` | `#allow/state=read` | Read only picked. Allow reads "Allow read only". |
| `read-some-write` | `#allow/state=read-some-write` | No level picked; Advanced open with the five read tools, `retry` and `reply`. "Allow 7 permissions". |
| `all-write` | `#allow/state=all-write` | Read and write picked; the overrides not in. "Allow read and write". |
| `all-write-override` | `#allow/state=all-write-override` | No level picked; Advanced open with read, write and `end_work_item`. "Allow 10 permissions". |
| `adding` | `#allow/state=adding` | As `read-some-write`, with the "+ Add" list open: `stop_run` and `refresh_issue` under Write, the three overrides with their conditions. |
| `custom-expiry` | `#allow/state=custom-expiry` | Read only, Custom picked with 45 days, "until 17 Dec". |
| `allowed` | `#allow/state=allowed` | After Allow: "Claude Code is connected", the name, the count of permissions and the end date, "You can close this tab." |
| `denied` | `#allow/state=denied` | After Deny: "Claude Code was not connected", "It can't see or change anything in this factory." |
| `invalid` | `#allow/state=invalid` | An expired or already answered request: "This request can't be used", "Start again from Claude Code." |

Every state stays live: levels, Advanced, the chips, "+ Add", the expiry buttons and both answers work, so any other mix can be reached from one of these by clicking.

Test ids: `allow-card`, `allow-name`, `allow-level-<read|write|full>`, `allow-advanced`, `allow-field`, `allow-chip-<tool>`, `allow-add`, `allow-add-menu`, `allow-expiry`, `allow-expiry-<1|7|30|90|custom>`, `allow-custom-days`, `allow-deny`, `allow-allow`, and `allow-allowed`, `allow-denied`, `allow-invalid` for the end pages.

## Still open

- **What starts picked.** Nothing does, as asked. Other MCP consent pages often start on read only; that would save a click but grant Read unless changed.
- **Override conditions once picked.** They show on the Full access card and in the "+ Add" list, but not on an override's chip in the field. A hover or a line under the field could show them if needed.
- **The logo is faint in light.** It is the token page's own (`Brand.tsx` draws its light paths in the same colour in both themes); changing it would change the token page's approved states.
- **Custom limit.** 365 days is a guess; the box accepts 1 to 365 without saying so.
- **End pages' headings** keep their own wording ("Claude Code is connected") rather than the "Authorize" style of the request.
- **Where connections are listed and revoked.** Not part of this page; the end page doesn't link anywhere yet.

## For the client issue

Copy `src/components/AllowCard.tsx`, `src/lib/allow.ts` and `src/styles/allow.css` into `web/src/` at the same paths and serve the page at the OAuth authorize step, with the app name, `redirect_uri` and the request's validity from the authorization request. Add the ten states above to `web/pixel-diff/states/app.mjs`, each as `#allow/state=<name>` with a wait for `allow-card`, as `tokenState` does for the token page.
