import states, { type State, type Step } from "../../pixel-diff/states/app.mjs";
import { GO_FLOORS_SCENE } from "./fakeApi";
import { OLD_SCENES } from "./oldWorld";

const SCENES = [...OLD_SCENES, GO_FLOORS_SCENE];

// Relative, so the list works from a file:// copy of the page as well as from the dev server.
function address(scene: readonly string[] | undefined, route = ""): string {
  const query = scene?.length ? `?scene=${scene.map(encodeURIComponent).join(",")}` : "";
  return `fixtures.html${query}${route}`;
}

const withArg = (target: string, arg: string | number | undefined) => (arg === undefined ? target : `${target} ${arg}`);

// The steps a person repeats by hand after the address: clicks, hovers and typing. Waits and jumps only reach a page.
function byHand(step: Step): string | undefined {
  if ("click" in step) return `click ${withArg(step.click, step.arg)}`;
  if ("hover" in step) return `hover ${withArg(step.hover, step.arg)}`;
  if ("type" in step) return `type “${step.type}” into ${step.into}`;
  return undefined;
}

function StateEntry({ state }: { state: State }) {
  const steps = state.steps.map(byHand).filter((step) => step !== undefined);
  return (
    <li>
      <a href={address(state.scene, state.route)}>{state.name}</a>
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
      <ul>
        {SCENES.map((scene) => (
          <li key={scene}>
            <a href={address([scene])}>{scene}</a>
          </li>
        ))}
      </ul>
      <h2>States</h2>
      <ul>
        {states.map((state, i) => (
          <StateEntry key={`${i}-${state.name}`} state={state} />
        ))}
      </ul>
    </main>
  );
}
