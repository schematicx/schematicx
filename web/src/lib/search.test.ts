import { describe, expect, it } from "vitest";
import type { Factory, WorkItem, WorkItemStatus } from "../issueTypes";
import type { FactoryWorkItem } from "./inbox";
import { findFromHash, hashWithFind, searchResults } from "./search";

const ticket = (number: number, title: string, status: WorkItemStatus = "running"): WorkItem => ({
  id: `t${number}`, number, ref: `C-${number}`, links: [], title, repo: "o/r", route: [], currentStation: "build", currentTitle: "Build", status, since: 0, agents: [], pullRequests: [], subIssues: [], stations: {},
});

const floor = (key: string, name = key): Factory => ({ key, name, letter: key.charAt(0).toUpperCase(), color: "red" });
const onFloor = (factory: string, workItems: WorkItem[]): FactoryWorkItem[] => workItems.map((t) => ({ factory, workItem: t }));

const FLOORS = [floor("bugs", "Bugs"), floor("core", "Core")];
const keysOf = (text: string, workItems: FactoryWorkItem[], floors: Factory[] = FLOORS) =>
  searchResults(text, floors, workItems).map((r) => (r.kind === "floor" ? `floor:${r.key}` : r.shortKey));

describe("searchResults", () => {
  it("Given the floors Bugs and Core with two open tickets on Core When searching cor Then Core is found as Floor 2 with 2 open", () => {
    // Given
    const tickets = onFloor("core", [ticket(1, "Alpha"), ticket(2, "Beta"), ticket(3, "Gamma", "done")]);

    // When
    const results = searchResults("cor", FLOORS, tickets);

    // Then
    expect(results).toEqual([{ kind: "floor", key: "core", shortKey: "Floor 2", name: "Core", open: 2 }]);
  });

  it("Given a ticket titled Export invoices on Core When searching invoice Then that ticket is found with its number and floor name", () => {
    // Given
    const tickets = onFloor("core", [ticket(140, "Export invoices"), ticket(39, "Snap guides")]);

    // When
    const results = searchResults("invoice", FLOORS, tickets);

    // Then
    expect(results).toEqual([{ kind: "workItem", floor: "core", id: "t140", shortKey: "C-140", title: "Export invoices", floorName: "Core" }]);
  });

  it("Given a work item C-70 without an issue titled Tidy invoices When searching invoice Then it is found with C-70 as its short key", () => {
    // Given
    const tickets = onFloor("core", [{ ...ticket(0, "Tidy invoices"), id: "w1", ref: "C-70", number: undefined }]);

    // When
    const results = searchResults("invoice", FLOORS, tickets);

    // Then
    expect(results).toEqual([{ kind: "workItem", floor: "core", id: "w1", shortKey: "C-70", title: "Tidy invoices", floorName: "Core" }]);
  });

  it("Given work items C-3 from issue 57 and C-4 When searching c-3 Then only C-3 is found", () => {
    // Given
    const tickets = onFloor("core", [{ ...ticket(57, "Alpha"), ref: "C-3" }, { ...ticket(58, "Beta"), ref: "C-4" }]);

    // When
    const keys = keysOf("c-3", tickets);

    // Then
    expect(keys).toEqual(["C-3"]);
  });

  it("Given a work item without an issue When searching a number Then it is not found", () => {
    // Given
    const tickets = onFloor("core", [{ ...ticket(0, "Tidy invoices"), id: "w1", number: undefined }]);

    // When
    const results = searchResults("1", FLOORS, tickets);

    // Then
    expect(results).toEqual([]);
  });

  it.each(["14", "#14"])("Given tickets 14, 140 and 39 When searching %s Then 14 and 140 are found by number", (text) => {
    // Given
    const tickets = onFloor("core", [ticket(14, "Retry uploads"), ticket(140, "Export invoices"), ticket(39, "Snap guides")]);

    // When
    const keys = keysOf(text, tickets);

    // Then
    expect(keys).toEqual(["C-14", "C-140"]);
  });

  it("Given a floor Core and a ticket titled Core layout When searching cORE Then both are found", () => {
    // Given
    const tickets = onFloor("bugs", [ticket(5, "Core layout")]);

    // When
    const keys = keysOf("cORE", tickets);

    // Then
    expect(keys).toEqual(["floor:core", "C-5"]);
  });

  it("Given a done ticket When searching its title Then it is found", () => {
    // Given
    const tickets = onFloor("core", [ticket(5, "Fix the invoice footer", "done")]);

    // When
    const keys = keysOf("footer", tickets);

    // Then
    expect(keys).toEqual(["C-5"]);
  });

  it("Given floors Bugs and Core and core tickets listed before bugs tickets When searching a text all match Then the floors come first, then bugs' tickets, then core's", () => {
    // Given
    const floors = [floor("bugs", "Bugs o"), floor("core", "Core o")];
    const tickets = [...onFloor("core", [ticket(1, "one")]), ...onFloor("bugs", [ticket(2, "two")])];

    // When
    const keys = keysOf("o", tickets, floors);

    // Then
    expect(keys).toEqual(["floor:bugs", "floor:core", "C-2", "C-1"]);
  });

  it("Given ten tickets matching When searching Then only the first 8 are found", () => {
    // Given
    const tickets = onFloor("core", Array.from({ length: 10 }, (_, i) => ticket(i + 1, `Seat ${i + 1}`)));

    // When
    const keys = keysOf("seat", tickets);

    // Then
    expect(keys).toEqual(["C-1", "C-2", "C-3", "C-4", "C-5", "C-6", "C-7", "C-8"]);
  });

  it("Given floors and tickets When searching a text nothing contains Then nothing is found", () => {
    // Given
    const tickets = onFloor("core", [ticket(1, "Alpha")]);

    // When
    const results = searchResults("zzz", FLOORS, tickets);

    // Then
    expect(results).toEqual([]);
  });

  it("Given ticket 12 titled Trim logs When searching 12a Then it is not found by number", () => {
    // Given
    const tickets = onFloor("core", [ticket(12, "Trim logs")]);

    // When
    const results = searchResults("12a", FLOORS, tickets);

    // Then
    expect(results).toEqual([]);
  });
});

describe("findFromHash", () => {
  it.each([
    ["#overview/find=co", "co"],
    ["#overview/find=%2314", "#14"],
    ["#work-item/118/find=Snap%20guides", "Snap guides"],
    ["#issues/state=run/q=seat/find=co", "co"],
    ["#find=co", "co"],
  ])("Given the hash %s When reading its find segment Then the text is %s", (hash, text) => {
    // When
    const found = findFromHash(hash);

    // Then
    expect(found).toBe(text);
  });

  it.each(["", "#overview", "#issues/q=seat", "#overview/find="])("Given the hash '%s' with no find text When reading its find segment Then the text is empty", (hash) => {
    // When
    const found = findFromHash(hash);

    // Then
    expect(found).toBe("");
  });

  it("Given a find segment that is not valid URL encoding When reading it Then the raw text is kept", () => {
    // When
    const found = findFromHash("#overview/find=%E0%A4");

    // Then
    expect(found).toBe("%E0%A4");
  });
});

describe("hashWithFind", () => {
  it.each([
    ["#overview", "co", "#overview/find=co"],
    ["#overview/factory=core", "#14", "#overview/factory=core/find=%2314"],
    ["#work-item/118", "Snap guides", "#work-item/118/find=Snap%20guides"],
    ["#overview/find=c", "co", "#overview/find=co"],
    ["#issues/find=c/state=run", "co", "#issues/state=run/find=co"],
    ["", "co", "#find=co"],
  ])("Given the hash '%s' When setting the find text %s Then the hash is %s", (hash, text, expected) => {
    // When
    const next = hashWithFind(hash, text);

    // Then
    expect(next).toBe(expected);
  });

  it.each([
    ["#overview/find=co", "#overview"],
    ["#issues/state=run/find=co/q=seat", "#issues/state=run/q=seat"],
    ["#find=co", ""],
    ["#overview", "#overview"],
  ])("Given the hash %s When the find text is emptied Then the hash is '%s'", (hash, expected) => {
    // When
    const next = hashWithFind(hash, "");

    // Then
    expect(next).toBe(expected);
  });

  it("Given a hash with a ?from=inbox query When setting the find text Then the segment goes before the query", () => {
    // When
    const next = hashWithFind("#work-item/57?from=inbox", "co");

    // Then
    expect(next).toBe("#work-item/57/find=co?from=inbox");
  });

  it("Given a hash written with a find text When it is read back Then the same text comes out", () => {
    // Given
    const text = "a/b?c d#e";

    // When
    const read = findFromHash(hashWithFind("#overview", text));

    // Then
    expect(read).toBe(text);
  });
});
