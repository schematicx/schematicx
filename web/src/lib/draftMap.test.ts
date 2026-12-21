import { describe, expect, it } from "vitest";
import { stationFiles } from "../fixtures/oldDefinitions";
import { EDGES, FINAL, STATIONS } from "../fixtures/oldFloors";
import type { StationFile, StationFiles } from "../issueTypes";
import { addStation, connectNext, draftGraph, draftMeta, draftTitle, outcomesOf, removeOutcome, renameOutcome, retargetOutcome, updatePrompt, updateStation } from "./draftMap";

const file = (name: string, frontMatter: Record<string, unknown>): StationFile => ({ name, path: `factories/x/stations/${name}.md`, frontMatter, prompt: "", raw: "" });
const draftOf = (...stations: StationFile[]): StationFiles => ({ stations });

const meta = (frontMatter: Record<string, unknown>, prompt = "Work.\n") => draftMeta({ frontMatter, prompt });

describe("draftMeta", () => {
  it("Given a station started by hand that only reads, with a time limit of 20m When read Then the card line lists them in order", () => {
    // Given
    const frontMatter = { starts_on: { manual: true }, tools: ["Read", "Grep"], time_limit: "20m" };

    // When
    const line = meta(frontMatter);

    // Then
    expect(line).toBe("entry · read-only · 20m");
  });

  it("Given a station listing Bash When read Then it works in a worktree", () => {
    // Given
    const frontMatter = { tools: ["Read", "Bash"], time_limit: "2h" };

    // When
    const line = meta(frontMatter);

    // Then
    expect(line).toBe("worktree · 2h");
  });

  it("Given a wait station When read Then the line is waits for its condition", () => {
    // Given
    const frontMatter = { waits_for: "pr_merged", next: "plan" };

    // When
    const line = meta(frontMatter, "");

    // Then
    expect(line).toBe("waits for pr_merged");
  });

  it("Given the end, which has no file When read Then the line is terminal", () => {
    // Given
    const file = undefined;

    // When
    const line = draftMeta(file);

    // Then
    expect(line).toBe("terminal");
  });

  it("Given the old role, workspace and time_limit_minutes When read Then Go reads none of them", () => {
    // Given
    const frontMatter = { role: "review", workspace: "worktree", time_limit_minutes: 20 };

    // When
    const line = meta(frontMatter);

    // Then
    expect(line).toBe("read-only");
  });
});

describe("draftTitle", () => {
  it("Given spec_review When titled Then it reads Spec review", () => {
    // Given / When
    const title = draftTitle("spec_review");

    // Then
    expect(title).toBe("Spec review");
  });
});

describe("next editing", () => {
  it("Given no next When connecting to build Then the single next is the string build", () => {
    // Given / When
    const next = connectNext(undefined, "build");

    // Then
    expect(next).toBe("build");
  });

  it("Given an outcome named outcome When connecting again Then the new outcome is outcome-2", () => {
    // Given
    const next = { outcome: "build" };

    // When
    const connected = connectNext(next, "fix");

    // Then
    expect(connected).toStrictEqual({ outcome: "build", "outcome-2": "fix" });
  });

  it("Given two outcomes When one is renamed to the other Then next is unchanged", () => {
    // Given
    const next = { pass: "merge", changes: "fix" };

    // When
    const renamed = renameOutcome(next, "pass", "changes");

    // Then
    expect(renamed).toStrictEqual({ pass: "merge", changes: "fix" });
  });

  it("Given two outcomes When one is renamed Then its position and target stay", () => {
    // Given
    const next = { pass: "merge", changes: "fix" };

    // When
    const renamed = renameOutcome(next, "pass", "ok");

    // Then
    if (typeof renamed !== "object" || renamed === null) throw new Error("renamed is not an object");
    expect(Object.entries(renamed)).toStrictEqual([
      ["ok", "merge"],
      ["changes", "fix"],
    ]);
  });

  it("Given the only outcome When removed Then no next is left", () => {
    // Given / When
    const next = removeOutcome({ pass: "merge" }, "pass");

    // Then
    expect(next).toBeUndefined();
  });
});

describe("addStation", () => {
  it("Given a draft without station-1 When a station is added Then it is station-1 with the agent defaults and its path", () => {
    // Given
    const files = draftOf(file("build", { next: "done" }));

    // When
    const added = addStation(files, "x").stations.at(-1)!;

    // Then
    expect(added).toEqual({
      name: "station-1",
      path: "factories/x/stations/station-1.md",
      frontMatter: { tools: ["Read", "Grep", "Glob"] },
      prompt: "",
      raw: "---\ntools:\n  - Read\n  - Grep\n  - Glob\n---\n",
    });
  });

  it("Given a draft with no stations When a station is added Then its path is in the factory's stations folder", () => {
    // Given
    const files = draftOf();

    // When
    const added = addStation(files, "docs-site").stations[0]!;

    // Then
    expect(added.path).toBe("factories/docs-site/stations/station-1.md");
  });

  it("Given a draft with station-1 and station-3 When a station is added Then it takes the free name station-2", () => {
    // Given
    const files = draftOf(file("station-1", {}), file("station-3", {}));

    // When
    const names = addStation(files, "x").stations.map((s) => s.name);

    // Then
    expect(names).toEqual(["station-1", "station-3", "station-2"]);
  });

  it("Given a draft When a station is added Then the existing files are untouched", () => {
    // Given
    const files = draftOf(file("build", { next: "done" }));

    // When
    const added = addStation(files, "x");

    // Then
    expect(added.stations[0]).toBe(files.stations[0]);
    expect(files.stations).toHaveLength(1);
  });
});

describe("updatePrompt", () => {
  const withPrompt = (name: string, prompt: string): StationFile => ({ ...file(name, { label: name, next: "done" }), prompt });

  it("Given two stations When one prompt is updated Then only that prompt changes and the front matter stays", () => {
    // Given
    const files = draftOf(withPrompt("build", "old"), withPrompt("review", "other"));

    // When
    const updated = updatePrompt(files, "build", "new text");

    // Then
    expect(updated.stations[0]).toStrictEqual({ ...files.stations[0], prompt: "new text" });
    expect(updated.stations[1]).toBe(files.stations[1]);
  });

  it("Given a station with a prompt When the prompt is emptied Then it is the empty string", () => {
    // Given
    const files = draftOf(withPrompt("build", "old"));

    // When
    const updated = updatePrompt(files, "build", "");

    // Then
    expect(updated.stations[0]!.prompt).toBe("");
  });

  it("Given a draft When a prompt is updated Then the given files are not mutated", () => {
    // Given
    const files = draftOf(withPrompt("build", "old"));

    // When
    updatePrompt(files, "build", "new");

    // Then
    expect(files.stations[0]!.prompt).toBe("old");
  });
});

describe("draftGraph", () => {
  it("Given the unchanged core draft When turned into a graph Then its stations, lines and end are the old world's floor", () => {
    // Given
    const files = stationFiles("core")!;

    // When
    const graph = draftGraph(files);

    // Then
    const live = STATIONS.map(({ role: _role, ...s }) => (s.name === "spec_review" ? { ...s, waitsFor: "pr_merged" } : s));
    expect(graph.stations).toStrictEqual(live.map((s) => (s.name === "triage" ? { ...s, triggers: [{ kind: "issue", labels: ["factory:triage"] }, { kind: "manual" }] } : s)));
    expect(graph.edges).toStrictEqual(EDGES.map((e) => (e.to === FINAL.name ? { ...e, to: "end" } : e)));
    expect(graph.final).toStrictEqual({ name: "end", title: "Done" });
  });

  it("Given a draft whose build next changes When turned into a graph Then the edge from build changes", () => {
    // Given
    const draft = draftOf(file("build", { next: "fix" }), file("fix", { next: "end" }));

    // When
    const { edges } = draftGraph(draft);

    // Then
    expect(edges).toStrictEqual([
      { from: "build", to: "fix" },
      { from: "fix", to: "end" },
    ]);
  });

  it("Given a station with an outcome map When turned into a graph Then each outcome is an edge in key order", () => {
    // Given
    const draft = draftOf(file("review", { next: { pass: "merge", changes: "fix" } }));

    // When
    const { edges, stations } = draftGraph(draft);

    // Then
    expect(edges).toStrictEqual([
      { from: "review", to: "merge", outcome: "pass" },
      { from: "review", to: "fix", outcome: "changes" },
    ]);
    expect(stations).toStrictEqual([{ name: "review", title: "Review", agent: true }]);
  });

  it("Given a station starting on a schedule and by hand When turned into a graph Then its triggers list both", () => {
    // Given
    const draft = draftOf(file("audit", { starts_on: { schedule: "0 6 * * 1", manual: true }, next: "end" }));

    // When
    const { stations } = draftGraph(draft);

    // Then
    expect(stations[0]!.triggers).toStrictEqual([{ kind: "schedule", schedule: "0 6 * * 1" }, { kind: "manual" }]);
  });

  it("Given a station whose starts_on is the old list form When turned into a graph Then it is no entry and has no triggers", () => {
    // Given
    const draft = draftOf(file("audit", { starts_on: ["manual"], next: "end" }));

    // When
    const { stations } = draftGraph(draft);

    // Then
    expect(stations).toStrictEqual([{ name: "audit", title: "Audit", agent: true }]);
  });

  it("Given a station with waits_for and no prompt When turned into a graph Then it is a wait station", () => {
    // Given
    const draft = draftOf(file("sign-off", { waits_for: "person_approval", next: "end" }));

    // When
    const { stations } = draftGraph(draft);

    // Then
    expect(stations).toStrictEqual([{ name: "sign-off", title: "Sign-off", agent: false, waitsFor: "person_approval" }]);
  });
});

describe("draftGraph outcome targets", () => {
  it("Given an outcome map with a non-string target When turned into a graph Then that outcome gives no edge", () => {
    // Given
    const draft = draftOf(file("review", { next: { pass: "merge", broken: 3 } }));

    // When
    const { edges } = draftGraph(draft);

    // Then
    expect(edges).toStrictEqual([{ from: "review", to: "merge", outcome: "pass" }]);
  });
});

describe("updateStation", () => {
  it("Given a station with a role When the role is patched to undefined Then the key is removed and others stay", () => {
    // Given
    const files = draftOf(file("build", { role: "review", next: "fix" }));

    // When
    const updated = updateStation(files, "build", { role: undefined });

    // Then
    expect(updated.stations[0]!.frontMatter).toStrictEqual({ next: "fix" });
    expect(files.stations[0]!.frontMatter).toStrictEqual({ role: "review", next: "fix" });
  });

  it("Given a station When a key is patched to a value Then the key is set and other stations are untouched", () => {
    // Given
    const files = draftOf(file("build", { next: "fix" }), file("fix", { next: "done" }));

    // When
    const updated = updateStation(files, "build", { workspace: "worktree" });

    // Then
    expect(updated.stations[0]!.frontMatter).toStrictEqual({ next: "fix", workspace: "worktree" });
    expect(updated.stations[1]).toBe(files.stations[1]);
  });
});

describe("outcomesOf", () => {
  it("Given an empty string next When read Then there are no exits", () => {
    // Given / When
    const outcomes = outcomesOf("");

    // Then
    expect(outcomes).toEqual([]);
  });

  it("Given a string next When read Then there is one unnamed exit", () => {
    // Given / When
    const outcomes = outcomesOf("review");

    // Then
    expect(outcomes).toEqual([{ outcome: "", target: "review" }]);
  });

  it.each([[null], [undefined], [42], [true]])("Given a next of %s When read Then there are no exits", (next) => {
    // Given / When
    const outcomes = outcomesOf(next);

    // Then
    expect(outcomes).toEqual([]);
  });

  it("Given an outcome map with a non-string target When read Then that entry is skipped", () => {
    // Given
    const next = { pass: "merge", fail: 7, other: null };

    // When
    const outcomes = outcomesOf(next);

    // Then
    expect(outcomes).toEqual([{ outcome: "pass", target: "merge" }]);
  });
});

describe("retargetOutcome", () => {
  it("Given a string next When the unnamed exit is retargeted Then the new target is returned", () => {
    // Given / When
    const next = retargetOutcome("review", "", "merge");

    // Then
    expect(next).toEqual("merge");
  });

  it("Given a string next When a named outcome is retargeted Then the string is unchanged", () => {
    // Given / When
    const next = retargetOutcome("review", "pass", "merge");

    // Then
    expect(next).toEqual("review");
  });

  it.each([[null], [undefined], [42]])("Given a next of %s When retargeted Then it is returned unchanged", (input) => {
    // Given / When
    const next = retargetOutcome(input, "pass", "merge");

    // Then
    expect(next).toEqual(input);
  });

  it("Given an outcome map When an outcome that does not exist is retargeted Then next is unchanged", () => {
    // Given
    const input = { pass: "merge", fail: "spec" };

    // When
    const next = retargetOutcome(input, "missing", "build");

    // Then
    expect(next).toEqual({ pass: "merge", fail: "spec" });
    expect(input).toEqual({ pass: "merge", fail: "spec" });
  });

  it("Given an outcome map When an existing outcome is retargeted Then only its target changes and input is not mutated", () => {
    // Given
    const input = { pass: "merge", fail: "spec" };

    // When
    const next = retargetOutcome(input, "fail", "build");

    // Then
    expect(next).toEqual({ pass: "merge", fail: "build" });
    expect(input).toEqual({ pass: "merge", fail: "spec" });
  });
});

describe("removeOutcome", () => {
  it("Given a string next When the unnamed exit is removed Then no next is left", () => {
    // Given / When
    const next = removeOutcome("review", "");

    // Then
    expect(next).toBeUndefined();
  });

  it("Given a string next When a named outcome is removed Then the string stays", () => {
    // Given / When
    const next = removeOutcome("review", "pass");

    // Then
    expect(next).toEqual("review");
  });

  it.each([[null], [undefined], [42]])("Given a next of %s When an outcome is removed Then it is returned unchanged", (input) => {
    // Given / When
    const next = removeOutcome(input, "pass");

    // Then
    expect(next).toEqual(input);
  });

  it("Given two outcomes When one is removed Then the other remains and input is not mutated", () => {
    // Given
    const input = { pass: "merge", fail: "spec" };

    // When
    const next = removeOutcome(input, "fail");

    // Then
    expect(next).toEqual({ pass: "merge" });
    expect(input).toEqual({ pass: "merge", fail: "spec" });
  });
});
