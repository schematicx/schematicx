import { factoryKey, pendingIcon } from "../lib/factories";
import type { CreatedFactory } from "../lib/newFactory";
import type { FactoryLayout, StationFile, StationFiles } from "../types";
import { prUrl } from "./world";

const stationFile = (factory: string, name: string, frontMatter: Record<string, unknown>, yaml: string, prompt: string): StationFile => ({
  name,
  path: `factories/${factory}/stations/${name}.md`,
  frontMatter,
  prompt,
  raw: `---\n${yaml}---\n${prompt}`,
});

const CORE_STATION_FILES: StationFile[] = [
  stationFile("core", "triage", { starts_on: [{ issue: { labels: ["factory:triage"] } }, "manual"], workspace: "clone-readonly", time_limit_minutes: 10, next: { xs: "build", s: "build", m: "plan", l: "spec", xl: "spec" } }, "starts_on:\n  - {issue: {labels: [factory:triage]}}\n  - manual\nworkspace: clone-readonly\ntime_limit_minutes: 10\nnext:\n  xs: build\n  s: build\n  m: plan\n  l: spec\n  xl: spec\n", "Size the issue and pick the route.\n"),
  stationFile("core", "spec", { role: "spec", workspace: "worktree", time_limit_minutes: 30, next: "spec_review" }, "role: spec\nworkspace: worktree\ntime_limit_minutes: 30\nnext: spec_review\n", "Write the spec and open the spec pull request.\n"),
  stationFile("core", "spec_review", { waits_for: "spec_pr_merged", next: "plan" }, "waits_for: spec_pr_merged\nnext: plan\n", ""),
  stationFile("core", "plan", { workspace: "clone-readonly", time_limit_minutes: 20, tools: ["Read", "Grep", "Glob"], next: "build" }, "workspace: clone-readonly\ntime_limit_minutes: 20\ntools:\n  - Read\n  - Grep\n  - Glob\nnext: build\n", "Read the spec and split the work into steps.\n"),
  stationFile("core", "build", { workspace: "worktree", time_limit_minutes: 60, tools: ["Read", "Edit", "Bash"], next: "review" }, "workspace: worktree\ntime_limit_minutes: 60\ntools:\n  - Read\n  - Edit\n  - Bash\nnext: review\n","Implement the plan and open a pull request.\n"),
  stationFile("core", "review", { role: "review", workspace: "clone-readonly", time_limit_minutes: 20, tools: ["Read", "Grep"], next: { pass: "merge", changes: "fix" } }, "role: review\nworkspace: clone-readonly\ntime_limit_minutes: 20\ntools:\n  - Read\n  - Grep\nnext:\n  pass: merge\n  changes: fix\n", "Review the pull request against the spec.\n"),
  stationFile("core", "fix", { workspace: "worktree", time_limit_minutes: 30, tools: ["Read", "Edit", "Bash"], next: "review" }, "workspace: worktree\ntime_limit_minutes: 30\ntools:\n  - Read\n  - Edit\n  - Bash\nnext: review\n", "Fix what the review asked for.\n"),
  stationFile("core", "merge", { role: "merge", workspace: "clone-readonly", time_limit_minutes: 10, tools: ["merge_pr"], next: { merged: "done", conflict: "build" } }, "role: merge\nworkspace: clone-readonly\ntime_limit_minutes: 10\ntools:\n  - merge_pr\nnext:\n  merged: done\n  conflict: build\n","Merge the approved pull request.\n"),
  stationFile("core", "done", { terminal: true }, "terminal: true\n", ""),
];

const MINIMAL_STATION_FILES: StationFile[] = [
  stationFile("minimal", "build", { tools: ["Read", "Edit"] }, "tools:\n  - Read\n  - Edit\n", "Implement the issue and open a pull request.\n"),
  stationFile("minimal", "review", { tools: ["Read"], next: { pass: "merge", changes: "build" } }, "tools:\n  - Read\nnext:\n  pass: merge\n  changes: build\n", "Review the pull request.\n"),
];

/** The answer to `GET /api/factories/{key}/stations`, or null for a key the fixture world does not serve. */
export function stationFiles(key: string): StationFiles | null {
  if (key === "core") return { stations: CORE_STATION_FILES };
  if (key === "minimal") return { stations: MINIMAL_STATION_FILES };
  return null;
}

const MERGE_BUILD_SIDES = { a0: { side: "b", t: 0.5 }, a1: { side: "b", t: 0.5 } } as const;

/** A saved map layout of the core factory: `fix` moved, and the `merge>build` line drawn under the cards. */
export const CORE_LAYOUT: FactoryLayout = {
  pos: { fix: [640, 372] },
  lines: { "merge>build": { ...MERGE_BUILD_SIDES, c: [[355, 470], [835, 470]] } },
};

/** The `layout` scene's saved layout of core: the design's `layout=shaped` sample, with the shaped line lower. */
export const SHAPED_LAYOUT: FactoryLayout = {
  ...CORE_LAYOUT,
  lines: { "merge>build": { ...MERGE_BUILD_SIDES, c: [[355, 520], [835, 520]] } },
};

/** The `layout-moved` scene's saved layout of core: the design's `layout=moved` sample, `fix` moved and no shaped line. */
export const MOVED_LAYOUT: FactoryLayout = { pos: { fix: [640, 372] }, lines: {} };

const DEFINITION_REPO = "acathorp/factory-definitions";
const FIRST_NEW_PULL_REQUEST = 12;

/** The answer to `POST /api/factories` for the `n`th pull request opened since the page started. */
export function createdFactory(name: string, n: number): CreatedFactory {
  const pullRequest = FIRST_NEW_PULL_REQUEST + n;
  return { key: factoryKey(name),...pendingIcon(name), pullRequest, url: prUrl(DEFINITION_REPO, pullRequest) };
}

/** The answer to `POST /api/factories/{key}/edits` for the `n`th pull request opened since the page started. */
export function editedFactory(n: number): { pullRequest: number; url: string } {
  const pullRequest = FIRST_NEW_PULL_REQUEST + n;
  return { pullRequest, url: prUrl(DEFINITION_REPO, pullRequest) };
}

/** The engine's refusal text for a name whose new-factory pull request is open, or null when none is. */
export function openPullRequestRefusal(name: string, pending: readonly string[]): string | null {
  const key = factoryKey(name);
  if (!pending.includes(key)) return null;
  const pullRequest = FIRST_NEW_PULL_REQUEST - 1;
  return `the key '${key}' has an open new-factory pull request: #${pullRequest} ${prUrl(DEFINITION_REPO, pullRequest)}`;
}
