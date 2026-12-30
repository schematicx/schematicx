import { beforeEach, describe, expect, it } from "vitest";
import type { StationFiles } from "../issueTypes";
import { clearKeptDraft, readKeptDraft, sameFiles, writeKeptDraft, type KeptDraft } from "./draftStore";

const files = (prompt = "Sort the issue.\n", limit = 10): StationFiles => ({
  stations: [
    {
      name: "triage",
      path: "factories/core/stations/triage.md",
      frontMatter: { label: "triage", time_limit_minutes: limit },
      prompt,
      raw: `---\nlabel: triage\ntime_limit_minutes: ${limit}\n---\n${prompt}`,
    },
  ],
});

const entry = (draft: StationFiles): KeptDraft => ({ version: 1, base: files(), draft, positions: {} });

beforeEach(() => localStorage.clear());

describe("kept drafts", () => {
  it("Given a written entry for core When it is read Then the same entry comes back", () => {
    // Given
    const kept = entry(files("Edited.\n", 25));
    writeKeptDraft("core", kept);

    // When
    const read = readKeptDraft("core");

    // Then
    expect(read).toEqual(kept);
  });

  it("Given a written entry whose draft deletes a broken file When it is read Then the deletion comes back with the file's text", () => {
    // Given
    const kept = entry({ ...files("Edited.\n"), brokenDeletes: [{ path: "factories/core/stations/audit.md", raw: "---\nAudit.\n" }] });
    writeKeptDraft("core", kept);

    // When
    const read = readKeptDraft("core");

    // Then
    expect(read).toStrictEqual(kept);
  });

  it("Given a stored draft whose broken-file deletions are bare paths When core's entry is read Then it loads without them", () => {
    // Given
    const draft = { ...files("Edited.\n"), brokenDeletes: ["factories/core/stations/audit.md"] };
    localStorage.setItem("factoryDraft.core", JSON.stringify({ version: 1, base: files(), draft, positions: {} }));

    // When
    const read = readKeptDraft("core");

    // Then
    expect(read).toStrictEqual(entry(files("Edited.\n")));
  });

  it("Given nothing stored When core's entry is read Then it is null", () => {
    // Given
    localStorage.clear();

    // When
    const read = readKeptDraft("core");

    // Then
    expect(read).toBeNull();
  });

  it("Given entries written for two floors When each is read Then each floor gets its own draft", () => {
    // Given
    writeKeptDraft("core", entry(files("Core edit.\n")));
    writeKeptDraft("bugs", entry(files("Bugs edit.\n")));

    // When
    const both = [readKeptDraft("core"), readKeptDraft("bugs")];

    // Then
    expect(both.map((e) => e?.draft.stations[0]!.prompt)).toEqual(["Core edit.\n", "Bugs edit.\n"]);
  });

  it("Given entries for two floors When core's entry is cleared Then core reads null and bugs keeps its entry", () => {
    // Given
    writeKeptDraft("core", entry(files("Core edit.\n")));
    writeKeptDraft("bugs", entry(files("Bugs edit.\n")));

    // When
    clearKeptDraft("core");

    // Then
    expect(readKeptDraft("core")).toBeNull();
    expect(readKeptDraft("bugs")?.draft.stations[0]!.prompt).toBe("Bugs edit.\n");
  });

  it("Given a stored value that is not JSON When core's entry is read Then it is null", () => {
    // Given
    localStorage.setItem("factoryDraft.core", "{not json");

    // When
    const read = readKeptDraft("core");

    // Then
    expect(read).toBeNull();
  });

  it("Given a stored value with another version When core's entry is read Then it is null", () => {
    // Given
    localStorage.setItem("factoryDraft.core", JSON.stringify({ ...entry(files()), version: 2 }));

    // When
    const read = readKeptDraft("core");

    // Then
    expect(read).toBeNull();
  });

  it("Given a stored entry whose draft has no stations list When core's entry is read Then it is null", () => {
    // Given
    localStorage.setItem("factoryDraft.core", JSON.stringify({ version: 1, base: files(), draft: {}, positions: {} }));

    // When
    const read = readKeptDraft("core");

    // Then
    expect(read).toBeNull();
  });

  it("Given a draft stored when the files still listed helpers When core's entry is read Then it loads with its stations", () => {
    // Given
    const withHelpers = (f: StationFiles) => ({ ...f, helpers: ["implementer"] });
    const stored = { version: 1, base: withHelpers(files()), draft: withHelpers(files("Edited.\n")), positions: { spec: [1, 2] } };
    localStorage.setItem("factoryDraft.core", JSON.stringify(stored));

    // When
    const read = readKeptDraft("core");

    // Then
    expect(read).toStrictEqual({ version: 1, base: files(), draft: files("Edited.\n"), positions: { spec: [1, 2] } });
  });
});

describe("sameFiles", () => {
  it("Given two copies of the same files When compared Then they are the same", () => {
    // Given
    const a = files();
    const b = files();

    // When
    const same = sameFiles(a, b);

    // Then
    expect(same).toBe(true);
  });

  it("Given files whose prompt differs When compared Then they are not the same", () => {
    // Given
    const a = files("One.\n");
    const b = files("Two.\n");

    // When
    const same = sameFiles(a, b);

    // Then
    expect(same).toBe(false);
  });

  it("Given files whose front matter differs When compared Then they are not the same", () => {
    // Given
    const a = files("Same.\n", 10);
    const b = files("Same.\n", 25);

    // When
    const same = sameFiles(a, b);

    // Then
    expect(same).toBe(false);
  });

  it("Given files where one has an extra station When compared Then they are not the same", () => {
    // Given
    const a = files();
    const b = { ...files(), stations: [...files().stations, { ...files().stations[0]!, name: "spec" }] };

    // When
    const same = sameFiles(a, b);

    // Then
    expect(same).toBe(false);
  });
});
