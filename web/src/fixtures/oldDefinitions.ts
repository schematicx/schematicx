import type { StationFile, StationFiles } from "../issueTypes";

// The station files of the old client's fixture world (refs/old/clean:web/src/fixtures/definitions.ts), which its
// definition editor's tests edit: core's beltify definition and the minimal chain.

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
