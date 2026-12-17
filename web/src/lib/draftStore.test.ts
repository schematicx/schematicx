import { beforeEach, expect, test } from "vitest";
import type { StationFiles } from "./draftMap";
import { clearKeptDraft, readKeptDraft, sameFiles, writeKeptDraft, type KeptDraft } from "./draftStore";

const files = (prompt = "Sort the issue.\n", limit = "1h"): StationFiles => ({
  stations: [
    {
      name: "triage",
      path: "factories/full/stations/triage.md",
      frontMatter: { next: "build", time_limit: limit },
      prompt,
      raw: `---\nnext: build\ntime_limit: ${limit}\n---\n${prompt}`,
    },
  ],
});

const entry = (draft: StationFiles): KeptDraft => ({ version: 1, base: files(), draft, positions: {} });

beforeEach(() => localStorage.clear());

test("Given a written entry for full When it is read Then the same entry comes back", () => {
  // Given an entry kept for full
  const kept = entry(files("Edited.\n", "2h"));
  writeKeptDraft("full", kept);

  // When reading it
  const read = readKeptDraft("full");

  // Then it is the entry written
  expect(read).toEqual(kept);
});

test("Given nothing stored When full's entry is read Then it is null", () => {
  // Given an empty store
  // When reading full's entry
  const read = readKeptDraft("full");

  // Then there is none
  expect(read).toBeNull();
});

test("Given entries for two factories When full's is cleared Then minimal keeps its own", () => {
  // Given entries for full and minimal
  writeKeptDraft("full", entry(files("Full edit.\n")));
  writeKeptDraft("minimal", entry(files("Minimal edit.\n")));

  // When clearing full's
  clearKeptDraft("full");

  // Then only minimal's is left
  expect([readKeptDraft("full"), readKeptDraft("minimal")?.draft.stations[0]?.prompt]).toEqual([null, "Minimal edit.\n"]);
});

test.each([
  ["not JSON", "{not json"],
  ["another version", JSON.stringify({ ...entry(files()), version: 2 })],
  ["a station without raw text", JSON.stringify({ ...entry(files()), draft: { stations: [{ name: "triage", path: "p", frontMatter: {}, prompt: "" }] } })],
  ["a position that is not a point", JSON.stringify({ ...entry(files()), positions: { triage: [1] } })],
])("Given a stored value that is %s When full's entry is read Then it is null", (_name, stored) => {
  // Given the stored value
  localStorage.setItem("factoryDraft.full", stored);

  // When reading full's entry
  const read = readKeptDraft("full");

  // Then it is not taken as a draft
  expect(read).toBeNull();
});

test("Given the same files When comparing them Then they are the same", () => {
  // Given two copies of the same files
  // When comparing them
  const same = sameFiles(files(), files());

  // Then they are the same
  expect(same).toBe(true);
});

test("Given files whose text changed on disk When comparing them with the kept base Then they differ", () => {
  // Given the base kept with a draft and the files as they are now
  const now = files("Sort the issue.\n", "2h");

  // When comparing them
  const same = sameFiles(files(), now);

  // Then they differ
  expect(same).toBe(false);
});
