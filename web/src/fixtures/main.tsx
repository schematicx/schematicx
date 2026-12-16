import { StrictMode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { App } from "../App";
import { parseRoute } from "../router";
import { fakeApi, SIGN_IN_STATES } from "./fakeApi";
import { followTheme } from "../lib/theme";

followTheme();

// The demo page (`web/fixtures.html`): the App over a fake server, which pixel-diff compares with the design.
// Each state is reached the way a user reaches it, through the DOM, so the components have no fixture branches.

const SAMPLE_PASTED_TOKEN = "sxk_8f3a1c9e7b2d4f60a5e1c3b7";

const container = document.getElementById("root");
if (!container) throw new Error("no #root element");
const rootElement: HTMLElement = container;

function whenRendered(selector: string): Promise<HTMLElement> {
  return new Promise((resolve) => {
    const find = () => rootElement.querySelector<HTMLElement>(selector);
    const now = find();
    if (now) return resolve(now);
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
  const input = (await whenRendered('[data-testid="token-input"]')) as HTMLInputElement;
  paste(input, SAMPLE_PASTED_TOKEN);
  (await whenRendered('[data-testid="token-continue"]')).click();
}

let root: Root | undefined;

function show() {
  root?.unmount();
  root = createRoot(rootElement);
  const route = parseRoute(window.location.hash);
  root.render(
    <StrictMode>
      <App api={fakeApi(route)} />
    </StrictMode>,
  );
  const state = route.params.state;
  if (route.page === "token" && state !== undefined && SIGN_IN_STATES.includes(state)) void signInThroughTheDom();
}

if (new URLSearchParams(window.location.search).get("static") === "1") {
  document.documentElement.classList.add("static");
}
window.addEventListener("hashchange", show);
show();
