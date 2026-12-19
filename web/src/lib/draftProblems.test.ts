import { describe, expect, it } from "vitest";
import { stationFiles } from "../fixtures/oldDefinitions";
import type { StationFile, StationFiles } from "../issueTypes";
import { updateStation } from "./draftMap";
import { draftProblems, issueTriggerLabels, parseStartsOn } from "./draftProblems";

const file = (name: string, frontMatter: Record<string, unknown>): StationFile => ({ name, path: `factories/x/stations/${name}.md`, frontMatter, prompt: "", raw: "" });
const draftOf = (...stations: StationFile[]): StationFiles => ({ stations });
const START = [{ issue: { labels: ["build"] } }];
const valid = (): StationFiles =>
  draftOf(file("build", { starts_on: START, time_limit_minutes: 10, next: "done" }), file("done", { terminal: true }));
const rulesOf = (files: StationFiles, station: string | null) => draftProblems(files).filter((p) => p.station === station).map((p) => p.rule);

describe("draftProblems", () => {
  it("Given the core factory as it is served When checked Then there are no problems", () => {
    // Given
    const files = stationFiles("core")!;

    // When
    const problems = draftProblems(files);

    // Then
    expect(problems).toEqual([]);
  });

  it("Given no station has starts_on When checked Then the factory has a no-entry error, and none once a station starts on manual", () => {
    // Given
    const broken = updateStation(valid(), "build", { starts_on: undefined });

    // When
    const before = draftProblems(broken);
    const after = draftProblems(updateStation(broken, "build", { starts_on: ["manual"] }));

    // Then
    expect(before).toEqual([expect.objectContaining({ station: null, rule: "no-entry", severity: "error" })]);
    expect(after).toEqual([]);
  });

  it("Given the only starts_on lists an item of no known kind When checked Then the factory has a no-entry error", () => {
    // Given
    const files = updateStation(valid(), "build", { starts_on: ["foo"] });

    // When
    const problems = draftProblems(files);

    // Then
    expect(problems).toEqual([expect.objectContaining({ station: null, rule: "no-entry", severity: "error" })]);
  });

  it("Given the only starting station uses starts_on with an issue trigger When checked Then there is no no-entry error", () => {
    // Given
    const files = valid();

    // When
    const rules = draftProblems(files).map((p) => p.rule);

    // Then
    expect(rules).not.toContain("no-entry");
  });

  it("Given a station with the old entry true and no starts_on When checked Then the factory has a no-entry error", () => {
    // Given
    const files = draftOf(file("build", { entry: true, time_limit_minutes: 10, next: "done" }), file("done", { terminal: true }));

    // When
    const rules = rulesOf(files, null);

    // Then
    expect(rules).toEqual(["no-entry"]);
  });

  it("Given two stations listing one issue trigger label When checked Then each has a label-used-twice error on that label naming both, and none once one label changes", () => {
    // Given
    const broken = draftOf(
      file("build", { starts_on: [{ issue: { labels: ["intake"] } }], time_limit_minutes: 10, next: "done" }),
      file("fix", { starts_on: [{ issue: { labels: ["intake"] } }, "manual"], time_limit_minutes: 10, next: "done" }),
      file("done", { terminal: true }),
    );

    // When
    const before = draftProblems(broken);
    const after = draftProblems(updateStation(broken, "fix", { starts_on: [{ issue: { labels: ["bugfix"] } }] }));

    // Then
    expect(before).toEqual([
      expect.objectContaining({ station: "build", rule: "label-used-twice", severity: "error", message: expect.stringContaining("build and fix") }),
      expect.objectContaining({ station: "fix", rule: "label-used-twice", severity: "error", message: expect.stringContaining("intake") }),
    ]);
    expect(before.map((p) => [p.key, p.label])).toEqual([["starts_on", "intake"], ["starts_on", "intake"]]);
    expect(after).toEqual([]);
  });

  it("Given a next with an empty target When checked Then that station has a no-target error, and none once a target is set", () => {
    // Given
    const broken = updateStation(valid(), "build", { next: "" });

    // When
    const before = rulesOf(broken, "build");
    const after = rulesOf(updateStation(broken, "build", { next: "done" }), "build");

    // Then
    expect(before).toEqual(["no-target"]);
    expect(after).toEqual([]);
  });

  it("Given an outcome with an empty target When checked Then that station has a no-target error under next", () => {
    // Given
    const files = updateStation(valid(), "build", { next: { pass: "done", fail: "" } });

    // When
    const problems = draftProblems(files);

    // Then
    expect(problems).toEqual([expect.objectContaining({ station: "build", key: "next", rule: "no-target", message: "next fail has no target" })]);
  });

  it("Given a next naming a missing station When checked Then that station has an unknown-target error, and none once the station exists", () => {
    // Given
    const broken = draftOf(
      file("build", { starts_on: START, time_limit_minutes: 10, next: { pass: "done", fail: "review" } }),
      file("done", { terminal: true }),
    );

    // When
    const before = draftProblems(broken);
    const after = draftProblems({ ...broken, stations: [...broken.stations, file("review", { time_limit_minutes: 10, next: "done" })] });

    // Then
    expect(before).toEqual([expect.objectContaining({ station: "build", key: "next", rule: "unknown-target", severity: "error" })]);
    expect(after).toEqual([]);
  });

  it("Given an outcome without a name When checked Then that station has an outcome-name error, and none once it is named", () => {
    // Given
    const broken = updateStation(valid(), "build", { next: { pass: "done", " ": "done" } });

    // When
    const before = rulesOf(broken, "build");
    const after = rulesOf(updateStation(broken, "build", { next: { pass: "done", fail: "done" } }), "build");

    // Then
    expect(before).toEqual(["outcome-name"]);
    expect(after).toEqual([]);
  });

  it("Given a terminal station with a next When checked Then it has a terminal-next error, and none once the next is removed", () => {
    // Given
    const broken = updateStation(valid(), "done", { next: "build" });

    // When
    const before = draftProblems(broken);
    const after = draftProblems(updateStation(broken, "done", { next: undefined }));

    // Then
    expect(before).toEqual([expect.objectContaining({ station: "done", rule: "terminal-next", severity: "error" })]);
    expect(before[0]!.key).toBeUndefined();
    expect(after).toEqual([]);
  });

  it("Given a non-terminal station without a next When checked Then it has a no-next error, and none once a next is set", () => {
    // Given
    const broken = draftOf(
      file("build", { starts_on: START, time_limit_minutes: 10, next: { pass: "done", fail: "review" } }),
      file("review", { time_limit_minutes: 10 }),
      file("done", { terminal: true }),
    );

    // When
    const before = draftProblems(broken);
    const after = draftProblems(updateStation(broken, "review", { next: "done" }));

    // Then
    expect(before).toEqual([expect.objectContaining({ station: "review", key: "next", rule: "no-next", severity: "error" })]);
    expect(after).toEqual([]);
  });

  it("Given a non-terminal station whose next is a number When checked Then it has a no-next error and no target error", () => {
    // Given
    const files = updateStation(valid(), "build", { next: 5 });

    // When
    const problems = draftProblems(files).filter((p) => p.station === "build");

    // Then
    expect(problems).toEqual([
      expect.objectContaining({ station: "build", key: "next", rule: "no-next", severity: "error", message: "Needs next: a station, or outcomes" }),
    ]);
  });

  it("Given a non-terminal station whose next is a boolean When checked Then it has a no-next error", () => {
    // Given
    const files = updateStation(valid(), "build", { next: true });

    // When
    const rules = rulesOf(files, "build");

    // Then
    expect(rules).toEqual(["no-next"]);
  });

  it("Given a non-terminal station whose next is an empty map When checked Then it has a no-next error", () => {
    // Given
    const files = updateStation(valid(), "build", { next: {} });

    // When
    const problems = draftProblems(files).filter((p) => p.station === "build");

    // Then
    expect(problems).toEqual([expect.objectContaining({ station: "build", key: "next", rule: "no-next", message: "Needs next: a station, or outcomes" })]);
  });

  it("Given a terminal station whose next is an empty map When checked Then it has no terminal-next error", () => {
    // Given
    const files = updateStation(valid(), "done", { next: {} });

    // When
    const problems = draftProblems(files);

    // Then
    expect(problems).toEqual([]);
  });

  it("Given a starting station whose next is an empty map and a second station When checked Then the second station is unreachable", () => {
    // Given
    const files = draftOf(file("build", { starts_on: START, time_limit_minutes: 10, next: {} }), file("done", { terminal: true }));

    // When
    const rules = rulesOf(files, "done");

    // Then
    expect(rules).toEqual(["unreachable"]);
  });

  it("Given the only starts_on is an issue trigger whose labels is not a list When checked Then there is no no-entry error", () => {
    // Given
    const files = updateStation(valid(), "build", { starts_on: [{ issue: { labels: "intake" } }] });

    // When
    const problems = draftProblems(files);

    // Then
    expect(problems).toEqual([]);
  });

  it("Given two stations with issue triggers whose labels is the same string, not a list When checked Then there is no label-used-twice error", () => {
    // Given
    const files = draftOf(
      file("build", { starts_on: [{ issue: { labels: "intake" } }], time_limit_minutes: 10, next: "done" }),
      file("fix", { starts_on: [{ issue: { labels: "intake" } }], time_limit_minutes: 10, next: "done" }),
      file("done", { terminal: true }),
    );

    // When
    const problems = draftProblems(files);

    // Then
    expect(problems).toEqual([]);
  });

  it("Given an Edit tool without a worktree workspace When checked Then the station has a workspace error, and none once it is a worktree", () => {
    // Given
    const broken = updateStation(valid(), "build", { workspace: "clone-readonly", tools: ["Read", "Edit"] });

    // When
    const before = draftProblems(broken);
    const after = draftProblems(updateStation(broken, "build", { workspace: "worktree" }));

    // Then
    expect(before).toEqual([expect.objectContaining({ station: "build", key: "workspace", rule: "tools-need-worktree", severity: "error" })]);
    expect(after).toEqual([]);
  });

  it("Given an open_pr tool and no workspace When checked Then the station has a workspace error", () => {
    // Given
    const files = updateStation(valid(), "build", { tools: ["open_pr"] });

    // When
    const rules = rulesOf(files, "build");

    // Then
    expect(rules).toEqual(["tools-need-worktree"]);
  });

  it("Given only read tools and a read-only workspace When checked Then there is no workspace error", () => {
    // Given
    const files = updateStation(valid(), "build", { workspace: "clone-readonly", tools: ["Read", "Grep"] });

    // When
    const problems = draftProblems(files);

    // Then
    expect(problems).toEqual([]);
  });

  it("Given a merge role without merge_pr When checked Then the station has a tools error, and none once merge_pr is added", () => {
    // Given
    const broken = updateStation(valid(), "build", { role: "merge", tools: ["Read"] });

    // When
    const before = draftProblems(broken);
    const after = draftProblems(updateStation(broken, "build", { tools: ["Read", "merge_pr"] }));

    // Then
    expect(before).toEqual([expect.objectContaining({ station: "build", key: "tools", rule: "merge-needs-merge-pr", severity: "error" })]);
    expect(after).toEqual([]);
  });

  it("Given a station no entry leads to When checked Then it has an unreachable error, and none once a next leads to it", () => {
    // Given
    const broken = { ...valid(), stations: [...valid().stations, file("island", { time_limit_minutes: 5, next: "done" })] };

    // When
    const before = draftProblems(broken);
    const after = draftProblems(updateStation(broken, "build", { next: { a: "done", b: "island" } }));

    // Then
    expect(before).toEqual([expect.objectContaining({ station: "island", rule: "unreachable", severity: "error" })]);
    expect(before[0]!.key).toBeUndefined();
    expect(after).toEqual([]);
  });

  it("Given a station reachable only through another station When checked Then it is not unreachable", () => {
    // Given
    const files = draftOf(
      file("a", { starts_on: START, time_limit_minutes: 5, next: "b" }),
      file("b", { time_limit_minutes: 5, next: "done" }),
      file("done", { terminal: true }),
    );

    // When
    const problems = draftProblems(files);

    // Then
    expect(problems).toEqual([]);
  });

  it("Given an agent station without a time limit When checked Then it has a time-limit error, and none once it is set", () => {
    // Given
    const broken = updateStation(valid(), "build", { time_limit_minutes: undefined });

    // When
    const before = draftProblems(broken);
    const after = draftProblems(updateStation(broken, "build", { time_limit_minutes: 30 }));

    // Then
    expect(before).toEqual([expect.objectContaining({ station: "build", key: "time_limit_minutes", rule: "no-time-limit", severity: "error" })]);
    expect(after).toEqual([]);
  });

  it("Given a waiting station and a terminal station without time limits When checked Then neither needs one", () => {
    // Given
    const files = draftOf(
      file("build", { starts_on: START, time_limit_minutes: 5, next: "wait" }),
      file("wait", { waits_for: "spec_pr_merged", next: "done" }),
      file("done", { terminal: true }),
    );

    // When
    const problems = draftProblems(files);

    // Then
    expect(problems).toEqual([]);
  });

  it("Given a prompt naming an outcome next lacks When checked Then the station has a prompt warning, and none once next has it", () => {
    // Given
    const broken = {
      ...valid(),
      stations: valid().stations.map((f) =>
        f.name === "build" ? { ...f, frontMatter: { ...f.frontMatter, next: { pass: "done", fail: "done" } }, prompt: "Finish with outcome `approved`.\n" } : f,
      ),
    };

    // When
    const before = draftProblems(broken);
    const after = draftProblems(updateStation(broken, "build", { next: { pass: "done", approved: "done" } }));

    // Then
    expect(before).toEqual([expect.objectContaining({ station: "build", rule: "prompt-outcome", severity: "warning" })]);
    expect(before[0]!.key).toBeUndefined();
    expect(after).toEqual([]);
  });

  it("Given a prompt naming an outcome next has When checked Then there is no prompt warning", () => {
    // Given
    const files = {
      ...valid(),
      stations: valid().stations.map((f) =>
        f.name === "build" ? { ...f, frontMatter: { ...f.frontMatter, next: { pass: "done", fail: "done" } }, prompt: "Finish with outcome `pass`.\n" } : f,
      ),
    };

    // When
    const problems = draftProblems(files);

    // Then
    expect(problems).toEqual([]);
  });
});

describe("parseStartsOn", () => {
  it("Given starts_on with an issue, a schedule, manual and an unknown item When parsed Then each keeps its kind in file order and the unknown one is other", () => {
    // Given
    const startsOn = [{ issue: { labels: ["intake"] } }, { schedule: "0 6 * * 1" }, "manual", { webhook: true }];

    // When
    const triggers = parseStartsOn(startsOn);

    // Then
    expect(triggers).toEqual([
      { kind: "issue", labels: ["intake"] },
      { kind: "schedule", schedule: "0 6 * * 1" },
      { kind: "manual" },
      { kind: "other", text: '{"webhook":true}' },
    ]);
  });

  it("Given an issue trigger whose labels is a string, not a list When parsed Then it is an issue trigger with no labels", () => {
    // Given
    const startsOn = [{ issue: { labels: "intake" } }];

    // When
    const triggers = parseStartsOn(startsOn);

    // Then
    expect(triggers).toEqual([{ kind: "issue", labels: [] }]);
  });

  it("Given an issue trigger whose labels is a string, not a list When the issue trigger labels are read Then there are none", () => {
    // Given
    const frontMatter = { starts_on: [{ issue: { labels: "intake" } }] };

    // When
    const labels = issueTriggerLabels(frontMatter);

    // Then
    expect(labels).toEqual([]);
  });

  it("Given an issue trigger whose labels mixes strings and non-strings When parsed Then only the strings are its labels", () => {
    // Given
    const startsOn = [{ issue: { labels: ["intake", 5, null, { name: "x" }, "hotfix"] } }];

    // When
    const triggers = parseStartsOn(startsOn);

    // Then
    expect(triggers).toEqual([{ kind: "issue", labels: ["intake", "hotfix"] }]);
  });

  it("Given two stations whose issue labels mix strings and non-strings sharing one string When checked Then only that string is used twice", () => {
    // Given
    const files = draftOf(
      file("build", { starts_on: [{ issue: { labels: ["intake", 5] } }], time_limit_minutes: 10, next: "done" }),
      file("fix", { starts_on: [{ issue: { labels: [5, "intake"] } }], time_limit_minutes: 10, next: "done" }),
      file("done", { terminal: true }),
    );

    // When
    const problems = draftProblems(files);

    // Then
    expect(problems.map((p) => [p.station, p.rule, p.label])).toEqual([
      ["build", "label-used-twice", "intake"],
      ["fix", "label-used-twice", "intake"],
    ]);
  });

  it("Given two issue triggers sharing a label and a blank label When the issue trigger labels are read Then each label is listed once without the blank", () => {
    // Given
    const frontMatter = { starts_on: [{ issue: { labels: ["intake", " "] } }, { issue: { labels: ["intake", "hotfix"] } }] };

    // When
    const labels = issueTriggerLabels(frontMatter);

    // Then
    expect(labels).toEqual(["intake", "hotfix"]);
  });
});
