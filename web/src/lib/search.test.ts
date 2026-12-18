import { describe, expect, it } from "vitest";
import type { WorkItemStatus, WorkItemSummary } from "../data/types";
import type { FactoryWire, WorkItemWire } from "../types";
import type { FactoryWorkItem } from "./search";
import { findFromHash, hashWithFind, matchesFind, searchResults } from "./search";

const item = (issue: number, title: string, more: Partial<WorkItemWire> = {}): WorkItemWire => ({
  id: `w-${issue}`,
  factory: "full",
  issue,
  title,
  repo: "acme/layout-studio",
  station: "build",
  status: "running",
  startedAt: "2026-12-03T14:20:00Z",
  ...more,
});

const SNAP = item(142, "Snap guides between frames");
const SWEEP = item(0, "Sweep 0 · Wed 09:00", { scheduledBy: "sweep" });

describe("matchesFind", () => {
  it.each([
    { name: "an empty text matches nothing", workItem: SNAP, text: "", want: false },
    { name: "a text of spaces matches nothing", workItem: SNAP, text: "   ", want: false },
    { name: "a # number matches the issue number", workItem: SNAP, text: "#142", want: true },
    { name: "a bare number matches the issue number", workItem: SNAP, text: "142", want: true },
    { name: "part of the number matches", workItem: SNAP, text: "#14", want: true },
    { name: "another number does not match", workItem: SNAP, text: "#143", want: false },
    { name: "a number does not match digits in the title", workItem: item(7, "Retry 142 uploads"), text: "142", want: false },
    { name: "a scheduled item, issue 0, never matches a number", workItem: SWEEP, text: "0", want: false },
    { name: "a scheduled item matches by its title", workItem: SWEEP, text: "sweep", want: true },
    { name: "part of the title matches ignoring case and spaces", workItem: SNAP, text: "  SNAP guides ", want: true },
    { name: "a text the title lacks does not match", workItem: SNAP, text: "zzz", want: false },
  ])("Given $name", ({ workItem, text, want }) => {
    // Given the work item and the text of the case

    // When matched
    const got = matchesFind(workItem, text);

    // Then
    expect(got).toBe(want);
  });
});

describe("findFromHash", () => {
  it.each([
    { name: "a hash without find=", hash: "#overview/zoom=80", want: "" },
    { name: "an encoded find=", hash: "#overview/find=%23142", want: "#142" },
    { name: "find= beside zoom=", hash: "#overview/find=snap%20guides/zoom=80", want: "snap guides" },
    { name: "a malformed escape", hash: "#overview/find=100%", want: "100%" },
  ])("Given $name When read Then the text is the decoded value", ({ hash, want }) => {
    // Given the hash of the case

    // When read
    const text = findFromHash(hash);

    // Then
    expect(text).toBe(want);
  });
});

describe("hashWithFind", () => {
  it.each([
    { name: "a text is added after the other segments", hash: "#overview/zoom=80", text: "#142", want: "#overview/zoom=80/find=%23142" },
    { name: "a text replaces the earlier one", hash: "#overview/find=snap/zoom=80", text: "sn", want: "#overview/zoom=80/find=sn" },
    { name: "an empty text removes the segment", hash: "#overview/find=snap", text: "", want: "#overview" },
    { name: "a query stays last", hash: "#overview?x=1", text: "a", want: "#overview/find=a?x=1" },
  ])("Given $name", ({ hash, text, want }) => {
    // Given the hash and text of the case

    // When the find is set
    const got = hashWithFind(hash, text);

    // Then
    expect(got).toBe(want);
  });

  it("Given a text with a malformed escape When written and read back Then it is the text as typed", () => {
    // Given
    const text = "50%";

    // When
    const read = findFromHash(hashWithFind("#overview", text));

    // Then
    expect(read).toBe(text);
  });
});


const ticket = (number: number, title: string, status: WorkItemStatus = "running"): WorkItemSummary => ({
  id: `t${number}`, issue: number, factory: "", title, repo: "o/r", station: "build", status, started: "", startedAt: "2026-12-03T14:20:00Z",
});

const floor = (key: string, name = key): FactoryWire => ({ key, name, letter: key.charAt(0).toUpperCase(), color: "red", stations: [], pendingEdits: [] });
const onFloor = (factory: string, workItems: WorkItemSummary[]): FactoryWorkItem[] => workItems.map((t) => ({ factory, workItem: { ...t, factory } }));

const FLOORS = [floor("bugs", "Bugs"), floor("core", "Core")];
const keysOf = (text: string, workItems: FactoryWorkItem[], floors: FactoryWire[] = FLOORS) =>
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
    expect(results).toEqual([{ kind: "workItem", floor: "core", id: "t140", shortKey: "#140", title: "Export invoices", floorName: "Core" }]);
  });

  it("Given a scheduled work item titled Tidy invoices When searching invoice Then it is found with an empty short key", () => {
    // Given
    const tickets = onFloor("core", [{ ...ticket(0, "Tidy invoices"), id: "w1", scheduledBy: "tidy" }]);

    // When
    const results = searchResults("invoice", FLOORS, tickets);

    // Then
    expect(results).toEqual([{ kind: "workItem", floor: "core", id: "w1", shortKey: "", title: "Tidy invoices", floorName: "Core" }]);
  });

  it("Given a work item without an issue When searching a number Then it is not found", () => {
    // Given
    const tickets = onFloor("core", [{ ...ticket(0, "Tidy invoices"), id: "w1", scheduledBy: "tidy" }]);

    // When
    const results = searchResults("0", FLOORS, tickets);

    // Then
    expect(results).toEqual([]);
  });

  it.each(["14", "#14"])("Given tickets 14, 140 and 39 When searching %s Then 14 and 140 are found by number", (text) => {
    // Given
    const tickets = onFloor("core", [ticket(14, "Retry uploads"), ticket(140, "Export invoices"), ticket(39, "Snap guides")]);

    // When
    const keys = keysOf(text, tickets);

    // Then
    expect(keys).toEqual(["#14", "#140"]);
  });

  it("Given a floor Core and a ticket titled Core layout When searching cORE Then both are found", () => {
    // Given
    const tickets = onFloor("bugs", [ticket(5, "Core layout")]);

    // When
    const keys = keysOf("cORE", tickets);

    // Then
    expect(keys).toEqual(["floor:core", "#5"]);
  });

  it("Given a done ticket When searching its title Then it is found", () => {
    // Given
    const tickets = onFloor("core", [ticket(5, "Fix the invoice footer", "done")]);

    // When
    const keys = keysOf("footer", tickets);

    // Then
    expect(keys).toEqual(["#5"]);
  });

  it("Given floors Bugs and Core and core tickets listed before bugs tickets When searching a text all match Then the floors come first, then bugs' tickets, then core's", () => {
    // Given
    const floors = [floor("bugs", "Bugs o"), floor("core", "Core o")];
    const tickets = [...onFloor("core", [ticket(1, "one")]), ...onFloor("bugs", [ticket(2, "two")])];

    // When
    const keys = keysOf("o", tickets, floors);

    // Then
    expect(keys).toEqual(["floor:bugs", "floor:core", "#2", "#1"]);
  });

  it("Given ten tickets matching When searching Then only the first 8 are found", () => {
    // Given
    const tickets = onFloor("core", Array.from({ length: 10 }, (_, i) => ticket(i + 1, `Seat ${i + 1}`)));

    // When
    const keys = keysOf("seat", tickets);

    // Then
    expect(keys).toEqual(["#1", "#2", "#3", "#4", "#5", "#6", "#7", "#8"]);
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
