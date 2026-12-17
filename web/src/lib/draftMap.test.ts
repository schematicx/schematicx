import { expect, test } from "vitest";
import type { StationFileWire } from "../types";
import { addStation, changedStations, deleteStation, draftGraph, draftMeta, draftTitle, replaceStation, updatePrompt, type StationFiles } from "./draftMap";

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

test("Given a factory with a new-station already When adding a station Then the next free name is used, in file-name order", () => {
  // Given Full with a station named new-station
  const withOne = addStation(FULL, "full").files;

  // When adding another
  const { files, name } = addStation(withOne, "full");

  // Then it is new-station-2, leading to end with no prompt, placed by name
  expect([name, files.stations.map((f) => f.name), files.stations[3]]).toEqual([
    "new-station-2",
    ["build", "implement", "new-station", "new-station-2", "review", "sign-off", "triage"],
    { name: "new-station-2", path: "factories/full/stations/new-station-2.md", frontMatter: { next: "end" }, prompt: "", raw: "---\nnext: end\n---\n" },
  ]);
});

test("Given a factory When deleting a station Then its file is gone and the change counts it", () => {
  // Given Full's files
  // When deleting Implement
  const draft = deleteStation(FULL, "implement");

  // Then Implement is no longer a file, and it counts as changed
  expect([draft.stations.map((f) => f.name), changedStations(draft, FULL)]).toEqual([["build", "review", "sign-off", "triage"], ["implement"]]);
});
