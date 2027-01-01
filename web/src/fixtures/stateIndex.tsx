import states, { type State, type Step } from "../../pixel-diff/states/app.mjs";
import { startOf } from "../../pixel-diff/states/start.mjs";
import "../styles/state-index.css";
import type { OldScene } from "./oldWorld";

// Each scene with a page it changes; a scene changes nothing on the page the demo opens at.
const OLD_SCENE_PAGES: Record<OldScene, string> = {
  agents: "#work-item/118",
  "prs-only": "#prs",
  "spawns-back": "#issues",
  overview: "#overview/factory=core",
  layout: "#overview/factory=core",
  "layout-moved": "#overview/factory=core",
  held: "#overview/factory=core",
  empty: "#issues",
  "one-floor": "#overview",
  "linear-failed": "#inbox",
};
// go-floors, which overviewWorldOf reads, keeps Go's sample floors in the old world.
const SCENES = [...Object.entries(OLD_SCENE_PAGES), ["go-floors", "#overview/factory=full"]] as const;

// The checks open every state in the old world. Query-relative, so a copy of the page saved under any name still links.
function address(scene: readonly string[] | undefined, hash: string): string {
  const query = [...(scene?.length ? [`scene=${scene.map(encodeURIComponent).join(",")}`] : []), "world=old"];
  return `?${query.join("&")}${hash}`;
}

const withArg = (target: string, arg: string | number | undefined) => (arg === undefined ? target : `${target} ${arg}`);

// The steps a person repeats by hand after the address: clicks, hovers and typing. Waits only hold the checks.
function byHand(step: Step): string | undefined {
  if ("click" in step) return `click ${withArg(step.click, step.arg)}`;
  if ("hover" in step) return `hover ${withArg(step.hover, step.arg)}`;
  if ("type" in step) return `type “${step.type}” into ${step.into}`;
  return undefined;
}

function StateEntry({ state }: { state: State }) {
  const start = startOf(state.steps);
  const steps = start.steps.map(byHand).filter((step) => step !== undefined);
  return (
    <li>
      <a href={address(state.scene, start.hash)}>{state.name}</a>
      {steps.length > 0 && <span className="state-index-steps"> then {steps.join(", ")}</span>}
    </li>
  );
}

/** The demo page's `#states`: every fixture scene and every pixel-diff state, each a link that opens it. */
export function StateIndex() {
  return (
    <main className="state-index">
      <h1>Demo page states</h1>
      <h2>Scenes</h2>
      <ul aria-label="Scenes">
        {SCENES.map(([scene, hash]) => (
          <li key={scene}>
            <a href={address([scene], hash)}>{scene}</a>
          </li>
        ))}
      </ul>
      <h2>States</h2>
      <ul aria-label="States">
        {states.map((state, i) => (
          <StateEntry key={`${i}-${state.name}`} state={state} />
        ))}
      </ul>
    </main>
  );
}
