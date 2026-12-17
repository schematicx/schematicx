import { expect, test } from "vitest";
import type { StationFileWire } from "../types";
import {
  addStation,
  changedStations,
  connectNext,
  deleteStation,
  draftGraph,
  draftMeta,
  draftTitle,
  outcomesOf,
  removeOutcome,
  renameOutcome,
  replaceStation,
  retargetOutcome,
  updatePrompt,
  updateStation,
  type StationFiles,
} from "./draftMap";
import { parseStation } from "./stationText";

const file = (name: string, frontMatter: Record<string, unknown>, head: string, prompt = `${name}.\n`): StationFileWire => ({
  name,
  path: `factories/full/stations/${name}.md`,
  frontMatter,
  prompt,
  raw: `---\n${head}\n---\n${prompt}`,
});

const FULL: StationFiles = {
  stations: [
    file("build", { spawns: ["implement"], next: "review" }, "spawns: [implement]\nnext: review"),
    file("implement", { next: "end" }, "next: end"),
    file("review", { next: { pass: "sign-off", changes: "build" } }, "next: { pass: sign-off, changes: build }"),
    file("sign-off", { waits_for: "person_approval", next: "end" }, "waits_for: person_approval\nnext: end", ""),
    file("triage", { starts_on: { label: "factory:ready" }, next: "build" }, "starts_on: { label: factory:ready }\nnext: build"),
  ],
};

test("Given station files When drawing their graph Then each file is a station in file order with its title and kind", () => {
  // Given the files of a factory with a wait station and a starting station
  // When drawing their graph
  const { stations } = draftGraph(FULL);

  // Then each is a station, the wait one a wait station, the one with starts_on a start
  expect(stations).toEqual([
    { name: "build", title: "Build", kind: "agent", spawned: 0 },
    { name: "implement", title: "Implement", kind: "agent", spawned: 0 },
    { name: "review", title: "Review", kind: "agent", spawned: 0 },
    { name: "sign-off", title: "Sign off", kind: "wait", waitsFor: "person_approval", spawned: 0 },
    { name: "triage", title: "Triage", kind: "agent", startsOn: { label: "factory:ready" }, spawned: 0 },
  ]);
});

test("Given station files When drawing their graph Then each exit and spawn is a line, outcomes named", () => {
  // Given the same files
  // When drawing their graph
  const { edges } = draftGraph(FULL);

  // Then there is a next line per exit and a spawn line per spawned station
  expect(edges).toEqual([
    { from: "build", to: "review", kind: "next" },
    { from: "build", to: "implement", kind: "spawn" },
    { from: "implement", to: "end", kind: "next" },
    { from: "review", to: "sign-off", outcome: "pass", kind: "next" },
    { from: "review", to: "build", outcome: "changes", kind: "next" },
    { from: "sign-off", to: "end", kind: "next" },
    { from: "triage", to: "build", kind: "next" },
  ]);
});

test("Given a station's file When its prompt is replaced Then the front matter text stays and only that file changes", () => {
  // Given the factory's files
  // When replacing Build's prompt
  const draft = updatePrompt(FULL, "build", "Build it.\n");

  // Then Build's text keeps its front matter with the new prompt, and the others are untouched
  expect([draft.stations[0]?.raw, changedStations(draft, FULL)]).toEqual(["---\nspawns: [implement]\nnext: review\n---\nBuild it.\n", ["build"]]);
});

test("Given a station's file When its whole text is replaced Then its front matter and prompt follow the text", () => {
  // Given the factory's files
  // When replacing Triage's text
  const draft = replaceStation(FULL, "triage", "---\nnext: review\n---\nNew.\n");

  // Then Triage's front matter and prompt are read from it
  const triage = draft.stations[4];
  expect([triage?.frontMatter, triage?.prompt]).toEqual([{ next: "review" }, "New.\n"]);
});

test("Given a station's file When its text is replaced by one that does not read Then the text is kept and the last front matter stays", () => {
  // Given the factory's files
  // When replacing Triage's text with front matter that is never closed
  const draft = replaceStation(FULL, "triage", "---\nnext: review\n");

  // Then the text is kept and the front matter is the one before
  const triage = draft.stations[4];
  expect([triage?.raw, triage?.frontMatter]).toEqual(["---\nnext: review\n", { starts_on: { label: "factory:ready" }, next: "build" }]);
});

test("Given a prompt edited and then put back When counting changes Then no station is changed", () => {
  // Given Build's prompt edited
  const edited = updatePrompt(FULL, "build", "Other.\n");

  // When putting it back
  const back = updatePrompt(edited, "build", "build.\n");

  // Then nothing is changed
  expect(changedStations(back, FULL)).toEqual([]);
});

test("Given front matter with waits_for When writing a card's settings line Then it says what the station waits for", () => {
  // Given a wait station's front matter
  // When writing its settings line
  const meta = draftMeta({ waits_for: "person_approval", next: "end" });

  // Then it names the wait
  expect(meta).toBe("waits for person_approval");
});

test("Given a station file name with dashes and underscores When titling it Then they read as spaces", () => {
  // Given two file names
  // When titling them
  const titles = ["sign-off", "spec_review"].map(draftTitle);

  // Then each reads as words
  expect(titles).toEqual(["Sign off", "Spec review"]);
});

test("Given a factory with station-1 already When adding a station Then station-2 is added, in file-name order", () => {
  // Given Full with one added station
  const withOne = addStation(FULL, "full").files;

  // When adding another
  const { files, name } = addStation(withOne, "full");

  // Then it is station-2, leading to end with no prompt, placed by name
  expect([name, files.stations.map((f) => f.name), files.stations[5]]).toEqual([
    "station-2",
    ["build", "implement", "review", "sign-off", "station-1", "station-2", "triage"],
    { name: "station-2", path: "factories/full/stations/station-2.md", frontMatter: { next: "end" }, prompt: "", raw: "---\nnext: end\n---\n" },
  ]);
});

test("Given station-1 deleted and station-2 kept When adding a station Then the free station-1 is used again", () => {
  // Given a draft with only station-2 added
  const twice = addStation(addStation(FULL, "full").files, "full").files;
  const gap = deleteStation(twice, "station-1");

  // When adding a station
  const { name } = addStation(gap, "full");

  // Then
  expect(name).toBe("station-1");
});

test("Given a factory When deleting a station Then its file is gone and the change counts it", () => {
  // Given Full's files
  // When deleting Implement
  const draft = deleteStation(FULL, "implement");

  // Then Implement is no longer a file, and it counts as changed
  expect([draft.stations.map((f) => f.name), changedStations(draft, FULL)]).toEqual([["build", "review", "sign-off", "triage"], ["implement"]]);
});

test("Given Build's file When updating its provider to codex Then its front matter and text carry provider codex", () => {
  // Given Full's files
  // When setting Build's provider
  const build = updateStation(FULL, "build", { provider: "codex" }).stations[0]!;

  // Then the front matter and the text that is written agree
  expect([build.frontMatter.provider, parseStation(build.raw)]).toEqual(["codex", { frontMatter: { spawns: ["implement"], next: "review", provider: "codex" }, prompt: "build.\n" }]);
});

test("Given Triage's starts_on When updating it to undefined Then its text has no starts_on key", () => {
  // Given Full's files
  // When removing Triage's starts_on
  const triage = updateStation(FULL, "triage", { starts_on: undefined }).stations[4]!;

  // Then the text names next only
  expect(triage.raw).toBe("---\nnext: build\n---\ntriage.\n");
});

test("Given a station with no next When reading its exits Then it has none", () => {
  // Given no next
  // When reading the exits
  // Then there are none
  expect(outcomesOf(undefined)).toEqual([]);
});

test("Given next as one station When reading its exits Then it is one unnamed exit", () => {
  // Given next: review
  // When reading the exits
  // Then one exit without a name
  expect(outcomesOf("review")).toEqual([{ outcome: "", target: "review" }]);
});

test("Given no next When connecting to Review Then next is Review", () => {
  // Given no next
  // When connecting to Review
  // Then next is the station
  expect(connectNext(undefined, "review")).toBe("review");
});

test("Given next as one station When connecting a second Then both become named outcomes", () => {
  // Given next: review
  // When connecting to Merge
  // Then the old exit is outcome next and the new one outcome
  expect(connectNext("review", "merge")).toEqual({ next: "review", outcome: "merge" });
});

test("Given outcomes with one named outcome When connecting another Then it is named outcome-2", () => {
  // Given an outcome named outcome
  // When connecting to End
  // Then the new one takes the next free name
  expect(connectNext({ pass: "merge", outcome: "build" }, "end")).toEqual({ pass: "merge", outcome: "build", "outcome-2": "end" });
});

test("Given outcomes pass and changes When renaming pass to ok Then ok leads where pass did, first still", () => {
  // Given pass and changes
  // When renaming pass to ok
  const next = renameOutcome({ pass: "merge", changes: "build" }, "pass", "ok");

  // Then the order and targets stay
  expect(Object.entries(next as object)).toEqual([["ok", "merge"], ["changes", "build"]]);
});

test.each([
  ["already an outcome", "changes"],
  ["not a name", "a b"],
  ["empty", " "],
])("Given outcomes pass and changes When renaming pass to a name that is %s Then next stays", (_, to) => {
  // Given pass and changes
  const next = { pass: "merge", changes: "build" };

  // When renaming pass
  // Then nothing changes
  expect(renameOutcome(next, "pass", to)).toBe(next);
});

test("Given outcome pass to Merge When retargeting it to End Then pass leads to End", () => {
  // Given pass to merge
  // When retargeting pass
  // Then
  expect(retargetOutcome({ pass: "merge", changes: "build" }, "pass", "end")).toEqual({ pass: "end", changes: "build" });
});

test("Given next as one station When retargeting the unnamed exit Then next is the new station", () => {
  // Given next: review
  // When retargeting it to End
  // Then
  expect(retargetOutcome("review", "", "end")).toBe("end");
});

test("Given outcomes pass and changes When removing pass Then changes is left", () => {
  // Given pass and changes
  // When removing pass
  // Then
  expect(removeOutcome({ pass: "merge", changes: "build" }, "pass")).toEqual({ changes: "build" });
});

test("Given next as one station When removing its exit Then there is no next", () => {
  // Given next: review
  // When removing the exit
  // Then next is gone
  expect(removeOutcome("review", "")).toBeUndefined();
});
