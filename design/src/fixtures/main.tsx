import "@fontsource-variable/geist/wght.css";
import "@fontsource-variable/geist-mono/wght.css";
import { createRoot } from "react-dom/client";
import { App } from "../App";
import { AccountMenu } from "../components/AccountMenu";
import { TOKEN_STATES, TokenCard, type TokenState } from "../components/TokenCard";
import { pageTheme } from "../lib/theme";
import "../styles.css";
import { FIXTURE_REPOS, fixtureFetcher, fixtureStream } from "./stream";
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
createRoot(root).render(
  token !== null ? (
    <main className="token-page">
      <TokenCard state={token} value={token === "wrong" ? SAMPLE_PASTED_TOKEN : ""} />
    </main>
  ) : (
    <App
      stream={fixtureStream(scenes, started)}
      fetcher={fixtureFetcher(scenes, pending, started)}
      organisation="example-org"
      repos={FIXTURE_REPOS}
      account={<AccountMenu onChangePassword={() => undefined} onSignOut={() => undefined} />}
    />
  ),
);
