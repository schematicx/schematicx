import type { FactoryStationsResponse } from "../types";
import type { StationFile } from "../issueTypes";

// The station files of the old client's fixture world (refs/old/clean:web/src/fixtures/definitions.ts) written in Go's
// definition format: core's beltify definition and the minimal chain. Go has no role or workspace key, and a station
// writes code, in a worktree, when its tools list Edit, Write or Bash; spec_review waits for pr_merged, which Go waits for.

const stationFile = (factory: string, name: string, frontMatter: Record<string, unknown>, yaml: string, prompt: string): StationFile => ({
  name,
  path: `factories/${factory}/stations/${name}.md`,
  frontMatter,
  prompt,
  raw: `---\n${yaml}---\n${prompt}`,
});

const TRIAGE_STARTS_ON = { label: "factory:triage", manual: true };
const TRIAGE_STARTS_ON_YAML = "starts_on: { label: \"factory:triage\", manual: true }\n";

const CORE_STATION_FILES: StationFile[] = [
  stationFile("core", "triage", { starts_on: TRIAGE_STARTS_ON, time_limit: "10m", next: { xs: "build", s: "build", m: "plan", l: "spec", xl: "spec" } }, `${TRIAGE_STARTS_ON_YAML}time_limit: 10m\nnext: { xs: build, s: build, m: plan, l: spec, xl: spec }\n`, "Size the issue and pick the route.\n"),
  stationFile("core", "spec", { tools: ["Edit", "Write"], time_limit: "30m", next: "spec_review" }, "tools: [Edit, Write]\ntime_limit: 30m\nnext: spec_review\n", "Write the spec and open the spec pull request.\n"),
  stationFile("core", "spec_review", { waits_for: "pr_merged", next: "plan" }, "waits_for: pr_merged\nnext: plan\n", ""),
  stationFile("core", "plan", { tools: ["Read", "Grep", "Glob"], time_limit: "20m", next: "build" }, "tools: [Read, Grep, Glob]\ntime_limit: 20m\nnext: build\n", "Read the spec and split the work into steps.\n"),
  stationFile("core", "build", { tools: ["Read", "Edit", "Bash"], time_limit: "60m", next: "review" }, "tools: [Read, Edit, Bash]\ntime_limit: 60m\nnext: review\n", "Implement the plan and open a pull request.\n"),
  stationFile("core", "review", { tools: ["Read", "Grep"], time_limit: "20m", next: { pass: "merge", changes: "fix" } }, "tools: [Read, Grep]\ntime_limit: 20m\nnext: { pass: merge, changes: fix }\n", "Review the pull request against the spec.\n"),
  stationFile("core", "fix", { tools: ["Read", "Edit", "Bash"], time_limit: "30m", next: "review" }, "tools: [Read, Edit, Bash]\ntime_limit: 30m\nnext: review\n", "Fix what the review asked for.\n"),
  stationFile("core", "merge", { tools: ["merge_pr"], time_limit: "10m", next: { merged: "end", conflict: "build" } }, "tools: [merge_pr]\ntime_limit: 10m\nnext: { merged: end, conflict: build }\n", "Merge the approved pull request.\n"),
];

const MINIMAL_STATION_FILES: StationFile[] = [
  stationFile("minimal", "triage", { starts_on: TRIAGE_STARTS_ON, next: "build" }, `${TRIAGE_STARTS_ON_YAML}next: build\n`, "Size the issue.\n"),
  stationFile("minimal", "build", { tools: ["Read", "Edit"], next: "review" }, "tools: [Read, Edit]\nnext: review\n", "Implement the issue and open a pull request.\n"),
  stationFile("minimal", "review", { tools: ["Read"], next: { pass: "merge", changes: "build" } }, "tools: [Read]\nnext: { pass: merge, changes: build }\n", "Review the pull request.\n"),
  stationFile("minimal", "merge", { tools: ["merge_pr"], next: { merged: "end", conflict: "build" } }, "tools: [merge_pr]\nnext: { merged: end, conflict: build }\n", "Merge the approved pull request.\n"),
];

/** The answer to `GET /api/factories/{key}/stations`, or null for a key the fixture world does not serve. */
export function stationFiles(key: string): FactoryStationsResponse | null {
  const answer = (stations: StationFile[]): FactoryStationsResponse => ({ saveBy: "pull_request", model: "claude-sonnet-5-5", stations, broken: [] });
  if (key === "core") return answer(CORE_STATION_FILES);
  if (key === "minimal") return answer(MINIMAL_STATION_FILES);
  return null;
}
