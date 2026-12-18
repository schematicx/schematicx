import { expect, test } from "vitest";
import type { WorkItemWire } from "../types";
import { inboxRows, searchInbox } from "./inbox";

function item(id: string, extra: Partial<WorkItemWire> = {}): WorkItemWire {
  return {
    id, issue: 1, title: `Title ${id}`, repo: "acme/widgets", factory: "full", station: "Build", status: "running",
    startedAt: "2026-12-03T10:00:00Z", ...extra,
  };
}

test.each([
  ["a needs-input item", item("w-1", { status: "needs-input" }), true],
  ["a failed item", item("w-1", { status: "failed" }), true],
  ["an item held for its PR's merge", item("w-1", { waitingOn: "github", waitingFor: "pr_merged", waitingPr: 4 }), true],
  ["an item held for the person's approval", item("w-1", { waitingFor: "person_approval" }), true],
  ["an item held for the person's reply", item("w-1", { waitingFor: "person_reply" }), true],
  ["a running item whose spawned agent asks the person", item("w-1", { status: "running", askingStation: "ux_probe" }), true],
  ["a running item", item("w-1", { status: "running" }), false],
  ["a needs-input item whose reply is pending", item("w-1", { status: "needs-input", replied: true }), false],
  ["a replied item held for its PR's merge", item("w-1", { status: "needs-input", replied: true, waitingFor: "pr_merged" }), true],
  ["a replied item whose spawned agent asks", item("w-1", { status: "needs-input", replied: true, askingStation: "ux_probe" }), true],
  ["a done item", item("w-1", { status: "done" }), false],
])("Given %s When listing the inbox Then it is listed: %s", (_, workItem, listed) => {
  // Given the work item

  // When
  const rows = inboxRows([workItem]);

  // Then
  expect(rows.map((row) => row.workItem.id)).toEqual(listed ? ["w-1"] : []);
});

test("Given waiting items started at different times and two at the same time When listing the inbox Then the newest comes first and ties go by issue number descending", () => {
  // Given
  const items = [
    item("w-1", { status: "failed", issue: 10, startedAt: "2026-12-03T09:00:00Z" }),
    item("w-2", { status: "failed", issue: 11, startedAt: "2026-12-03T11:00:00Z" }),
    item("w-3", { status: "failed", issue: 12, startedAt: "2026-12-03T11:00:00Z" }),
    item("w-4", { status: "failed", issue: 13, startedAt: "2026-12-03T10:00:00Z" }),
  ];

  // When
  const rows = inboxRows(items);

  // Then
  expect(rows.map((row) => row.workItem.id)).toEqual(["w-3", "w-2", "w-4", "w-1"]);
});

test.each([
  ["needs-input", { status: "needs-input" }, "Title w-1 is waiting for your answer."],
  ["failed", { status: "failed", station: "Review" }, "Title w-1 stopped at Review."],
  ["held for a merge", { waitingFor: "pr_merged" }, "Title w-1 is waiting for you to merge."],
  ["held for an approval", { waitingFor: "person_approval" }, "Title w-1 is waiting for your approval."],
  ["held for a reply", { waitingFor: "person_reply" }, "Title w-1 is waiting for your reply."],
  ["running-with-an-asking-spawn", { askingStation: "ux_probe" }, "Title w-1 is waiting for your answer to Ux probe."],
  ["replied-with-an-asking-spawn", { status: "needs-input", replied: true, askingStation: "ux_probe" }, "Title w-1 is waiting for your answer to Ux probe."],
] as const)("Given a %s item When listing the inbox Then its line reads as the old Inbox did", (_, extra, line) => {
  // Given
  const workItem = item("w-1", extra);

  // When
  const rows = inboxRows([workItem]);

  // Then
  expect(rows[0]?.line).toBe(line);
});

test("Given a waiting item When listing the inbox Then its row counts its age from when its station started", () => {
  // Given
  const workItem = item("w-1", { status: "failed", startedAt: "2026-12-03T10:00:00Z" });

  // When
  const rows = inboxRows([workItem]);

  // Then
  expect(rows[0]?.since).toBe(Date.parse("2026-12-03T10:00:00Z"));
});

const waiting = [
  item("w-1", { status: "failed", issue: 41, title: "Add a CSV export", station: "Review" }),
  item("w-2", { status: "needs-input", issue: 58, title: "Fix the login page" }),
  item("w-3", { waitingFor: "pr_merged", issue: 7, title: "Rename the invoice list" }),
];

test.each([
  ["part of a title, in another case", "csv EXPORT", ["w-1"]],
  ["an issue number with #", "#58", ["w-2"]],
  ["part of a row's line", "you to merge", ["w-3"]],
  ["part of a failed row's line", "stopped at review", ["w-1"]],
  ["text that only spaces surround", "  login  ", ["w-2"]],
  ["text nothing holds", "zzz", []],
  ["an empty query", "", ["w-2", "w-1", "w-3"]],
])("Given waiting items When searching the inbox for %s Then only the matching rows are kept", (_, query, ids) => {
  // Given
  const rows = inboxRows(waiting);

  // When
  const found = searchInbox(rows, query);

  // Then
  expect(found.map((row) => row.workItem.id)).toEqual(ids);
});
