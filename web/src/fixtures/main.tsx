import "@fontsource-variable/geist/wght.css";
import "@fontsource-variable/geist-mono/wght.css";
import { StrictMode, useLayoutEffect, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { App } from "../App";
import { parseRoute } from "../router";
import { fakeApi, overviewWorldOf, sameServer, SIGN_IN_STATES } from "./fakeApi";
import { pageTheme } from "../lib/theme";
import { writeKeptDraft } from "../lib/draftStore";
import type { Route } from "../router";
import { KEPT_DRAFTS } from "./sample";
import { oldScenes } from "./oldWorld";
import { AllowFixture, allowFixtureState } from "./allow";
import { INLINED_AVATARS } from "./avatars";

pageTheme().start();

// Only the dev server and the one-file demo carry the list, so web/dist, which the binary embeds, stays as small.
const stateIndex = __DEMO_INDEX__ ? await import("./stateIndex") : undefined;

// The demo page (`web/fixtures.html`): the App over a fake server, which pixel-diff compares with the design.
// Each state is reached the way a user reaches it, through the DOM, so the components have no fixture branches.

const SAMPLE_PASTED_TOKEN = "sxk_8f3a1c9e7b2d4f60a5e1c3b7";

const container = document.getElementById("root");
if (!container) throw new Error("no #root element");
const rootElement: HTMLElement = container;

// The fake server sends GitHub avatar URLs, which the page loads as it would from Go; the demo page has no network, so
// each is swapped for its inlined image as it lands in the DOM, before its request can fail.
function inlineAvatars(images: Iterable<HTMLImageElement>) {
  for (const img of images) {
    const inlined = INLINED_AVATARS[img.getAttribute("src") ?? ""];
    if (inlined !== undefined) img.setAttribute("src", inlined);
  }
}
new MutationObserver((mutations) => {
  for (const m of mutations) {
    if (m.target instanceof HTMLImageElement) inlineAvatars([m.target]);
    for (const node of m.addedNodes) {
      if (node instanceof HTMLImageElement) inlineAvatars([node]);
      else if (node instanceof Element) inlineAvatars(node.querySelectorAll("img"));
    }
  }
}).observe(rootElement, { childList: true, subtree: true, attributes: true, attributeFilter: ["src"] });

function whenRendered(selector: string): Promise<HTMLElement> {
  return new Promise((resolve) => {
    const find = () => rootElement.querySelector<HTMLElement>(selector);
    const now = find();
    if (now) {
      resolve(now);
      return;
    }
    const observer = new MutationObserver(() => {
      const found = find();
      if (!found) return;
      observer.disconnect();
      resolve(found);
    });
    observer.observe(rootElement, { childList: true, subtree: true });
  });
}

// React tracks an input's value itself, so a paste is the native setter followed by an input event.
function paste(input: HTMLInputElement, text: string) {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set?.call(input, text);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

async function signInThroughTheDom() {
  const input = await whenRendered('[data-testid="token-input"]');
  if (!(input instanceof HTMLInputElement)) throw new Error("the token field is not an input");
  paste(input, SAMPLE_PASTED_TOKEN);
  (await whenRendered('[data-testid="token-continue"]')).click();
}

// A draft kept from an earlier visit, as a person who edited and reloaded has it: `draft=<name>`, or `draft-dropped`.
function keepDraft(route: Route) {
  const scene = route.flags.has("draft-dropped") ? "draft-dropped" : route.params['draft'];
  const kept = scene !== undefined && Object.hasOwn(KEPT_DRAFTS, scene) ? KEPT_DRAFTS[scene] : undefined;
  if (kept) writeKeptDraft(kept.factory, { version: 1, base: { stations: kept.base }, draft: { stations: kept.draft }, positions: {} });
}

// `?scene=a,b` varies the old world on #issues, #inbox and #prs, as the old fixture page's scenes vary its world.
const scenes = oldScenes(window.location.search);
const overviewWorld = overviewWorldOf(window.location.search);
// As on the old fixture page, a run the old world starts with the page starts when the page loaded.
const pageStart = new Date().toISOString();

let root: Root | undefined;
let shown: Route | undefined;

// pixel-diff waits for `data-shown` to be the address before each next step, so no step acts on a page about to go.
// `current` is the address the page shows or follows; it is marked once the page that shows it has committed.
let current: string | undefined;
let committed = false;
const recordShown = () => {
  if (committed && current !== undefined) document.documentElement.dataset['shown'] = current;
};

// At commit, unless a hashchange is queued: one the same server answers can land before the first render.
function RecordShown({ children }: { children: ReactNode }) {
  useLayoutEffect(() => {
    committed = true;
    if (window.location.hash === current) recordShown();
  }, []);
  return children;
}

// The App writes some addresses with replaceState, which fires no hashchange and rebuilds nothing. Replacing an address
// whose hashchange is still queued is left to that hashchange, as the page for it is not built yet.
const replaceState = window.history.replaceState.bind(window.history);
window.history.replaceState = (...args: Parameters<History["replaceState"]>) => {
  const followed = window.location.hash === current;
  replaceState(...args);
  if (!followed) return;
  current = window.location.hash;
  recordShown();
};

// A hash the same server answers is left to the App, which follows it and keeps the focus, as in a search field.
function show() {
  const route = parseRoute(window.location.hash);
  if (shown !== undefined && sameServer(shown, route)) {
    shown = route;
    current = window.location.hash;
    recordShown();
    return;
  }
  shown = route;
  current = window.location.hash;
  committed = false;
  // A step can type into the page the hashchange replaces, so the new page's same field takes the focus it had.
  const focused = document.activeElement instanceof HTMLElement ? document.activeElement.dataset['testid'] : undefined;
  root?.unmount();
  root = createRoot(rootElement);
  keepDraft(route);
  const allow = allowFixtureState(route);
  root.render(
    <StrictMode>
      <RecordShown>
        {stateIndex !== undefined && route.page === "states" ? (
          <stateIndex.StateIndex />
        ) : allow !== null ? (
          <AllowFixture state={allow} />
        ) : (
          <App api={fakeApi(route, scenes, { overviewWorld, pageStart })} />
        )}
      </RecordShown>
    </StrictMode>,
  );
  if (focused !== undefined) void whenRendered(`[data-testid="${focused}"]`).then((field) => field.focus());
  const state = route.params['state'];
  if (route.page === "token" && state !== undefined && SIGN_IN_STATES.includes(state)) void signInThroughTheDom();
}

const query = new URLSearchParams(window.location.search);
if (query.get("static") === "1") {
  document.documentElement.classList.add("static");
}
// Only on asking, outside #root: the compare and the axe check screenshot and scan the whole page, so it would show.
if (stateIndex !== undefined && query.get("index") === "1") {
  const link = document.createElement("a");
  link.className = "state-index-link";
  link.href = "#states";
  link.textContent = "All states";
  document.body.append(link);
}
window.addEventListener("hashchange", show);
show();
