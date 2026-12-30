import "@fontsource-variable/geist/wght.css";
import "@fontsource-variable/geist-mono/wght.css";
import { createRoot } from "react-dom/client";
import { App } from "../App";
import { AccountMenu } from "../components/AccountMenu";
import { TOKEN_STATES, TokenCard, type TokenState } from "../components/TokenCard";
import { ALLOW_STATES, AllowCard, type AllowState } from "../components/AllowCard";
import { GoChatPage } from "../goChat/GoChatPage";
import { GoWorkItemPage } from "../goChat/GoWorkItemPage";
import { pageTheme } from "../lib/theme";
import "../styles.css";
import { FIXTURE_REPOS, fixtureFetcher, fixtureStream } from "./stream";
import { GO_PAGE_WORK_ITEMS, GO_WORK_ITEMS } from "./goChats";
import { SCENES, StartedWorkItems } from "./world";

// The demo page (`web/fixtures.html`, built; the engine serves it at `/fixtures.html`): the App over the fixture world.
// `?scene=a,b` varies the world (see `Scene` in world.ts); the pixel-diff harness names the scenes each state needs.
pageTheme().start();
const hashSegment = (name: string) => location.hash.split(/[/?]/).find((segment) => segment.startsWith(`${name}=`))?.slice(name.length + 1);
const pendingSegment = hashSegment("pending");
const pending = (pendingSegment ?? "").split(",").filter(Boolean).map(decodeURIComponent);
const root =document.getElementById("root");
if (!root) throw new Error("no #root element");
const asked = (new URLSearchParams(location.search).get("scene") ?? "").split(",");
const scenes = SCENES.filter((scene) => asked.includes(scene));
// Shared, so a work item the Run dialog starts through the fetcher shows on the stream's floor.
const started = new StartedWorkItems();

// The Go client's sample token, which its fixtures page pastes before a refused sign-in.
const SAMPLE_PASTED_TOKEN = "sxk_8f3a1c9e7b2d4f60a5e1c3b7";

// `#token[/state=wrong|locked|offline]`: the Go client's token page, drawn as Go's fixtures page leaves each state.
// Only a wrong token stays in the field there; an unknown state is no token page, so the hash falls through to the App.
function tokenState(): TokenState | null {
  if (location.hash.split(/[/?]/)[0] !== "#token") return null;
  const state = hashSegment("state") ?? "empty";
  return (TOKEN_STATES as readonly string[]).includes(state) ? (state as TokenState) : null;
}

const token = tokenState();

// `#allow[/state=<state>]`: the page Claude Code opens to ask for a connection, one state of ALLOW_STATES each.
function allowState(): AllowState | null {
  if (location.hash.split(/[/?]/)[0] !== "#allow") return null;
  const state = hashSegment("state") ?? "none";
  return (ALLOW_STATES as readonly string[]).includes(state) ? (state as AllowState) : null;
}
const allow = allowState();
// The fixture world's clock, 2 Nov 2026 14:00 UTC, so a 30-day connection ends on 2 Dec.
const ALLOW_NOW = Date.UTC(2026, 10, 2, 14, 0, 0);
const hashFlag = (flag: string) => location.hash.split(/[/?]/).includes(flag);

// What Go's fixtures page answers for every list, the empty one included: its sample's repositories and labels.
const ISSUES_START = { repositories: ["acme/layout-studio", "acme/billing"], factoryLabel: "factory:minimal", triggerLabel: "ready" };

// `#…/github-error`: GitHub can't be read, as Go's fixtures page answers with that flag.
const githubError = hashFlag("github-error") ? { tool: "gh", fix: "gh auth login" } : null;

// `#…/unreadable-repo`: a repository GitHub can't read, as Go's fixtures page answers with that flag.
const unreadableRepos = hashFlag("unreadable-repo") ? ["example/example"] : [];

// How far Go's `scroll=mid` scrolls the chat's output, in px.
const SCROLL_MID = 509;

// `#work-item/<id>/agent=<station>[/offline][/scroll=mid]` of one of Go's sample work items: Go's own chat page of its
// current agent, polling with `offline` and scrolled to the middle with `scroll=mid`. Without `agent=`, Go's work item
// page of it, under the floor of `back=overview/factory=<key>` when the hash names one.
function goWorkItemPage() {
  const [page, id] = location.hash.split(/[/?]/);
  if (page !== "#work-item" || id === undefined) return undefined;
  const pageItem = GO_PAGE_WORK_ITEMS[id];
  if (hashSegment("agent") === undefined) {
    if (pageItem === undefined) return undefined;
    const fromFloor = hashSegment("back") === "overview" ? (hashSegment("factory") ?? null) : null;
    return <GoWorkItemPage workItem={pageItem} fromFloor={fromFloor} />;
  }
  const item = GO_WORK_ITEMS[id];
  if (item === undefined) return undefined;
  return <GoChatPage item={item} offline={hashFlag("offline")} scrollTo={hashSegment("scroll") === "mid" ? SCROLL_MID : undefined} />;
}

createRoot(root).render(
  allow !== null ? (
    <main className="token-page allow-page">
      <AllowCard key={allow} state={allow} app="Claude Code" redirect="http://localhost:53682/callback" defaultName="Claude on my laptop" now={ALLOW_NOW} />
    </main>
  ) : token !== null ? (
    <main className="token-page">
      <TokenCard state={token} value={token === "wrong" ? SAMPLE_PASTED_TOKEN : ""} />
    </main>
  ) : (
    <App
      stream={fixtureStream(scenes, started)}
      fetcher={fixtureFetcher(scenes, pending, started)}
      organisation="example-org"
      repos={FIXTURE_REPOS}
      issuesStart={ISSUES_START}
      githubError={githubError}
      unreadableRepos={unreadableRepos}
      routedPage={goWorkItemPage()}
      account={<AccountMenu onChangePassword={() => undefined} onSignOut={() => undefined} />}
    />
  ),
);
