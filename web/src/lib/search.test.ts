import { describe, expect, it } from "vitest";
import type { WorkItemWire } from "../types";
import { findFromHash, hashWithFind, matchesFind } from "./search";

const item = (issue: number, title: string, more: Partial<WorkItemWire> = {}): WorkItemWire => ({
  id: `w-${issue}`,
  issue,
  title,
  repo: "acme/layout-studio",
  factory: "full",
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

