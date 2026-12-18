import { describe, expect, it } from "vitest";
import type { FactoryWire, WorkItemWire } from "../types";
import { inboxItems } from "./inbox";
import { issueFloors, issueWorkItems } from "./issueItems";
import { floorIssueRows, pillOf } from "./issues";

const wire = (id: string, patch: Partial<WorkItemWire> = {}): WorkItemWire => ({
  id, issue: Number(id), title: `Item ${id}`, repo: "o/r", factory: "core", station: "build", status: "running", startedAt: "2026-12-01T10:00:00Z", ...patch,
});

const factory = (key: string, patch: Partial<FactoryWire> = {}): FactoryWire => ({
  key, name: key, letter: key.charAt(0).toUpperCase(), color: "#888", stations: [], pendingEdits: [], ...patch,
});

describe("issueWorkItems", () => {
  it("Given a Go work item that failed When adapted Then the old page reads it as failed", () => {
    // Given
    const items = [wire("7", { status: "failed" })];

    // When
    const [row] = issueWorkItems(items, [factory("core")]);

    // Then
    expect(row?.workItem.status).toBe("failed");
  });

  it("Given each Go status When adapted Then running, needs-input and done keep their old names", () => {
    // Given
    const items = [wire("1", { status: "running" }), wire("2", { status: "needs-input" }), wire("3", { status: "done" })];

    // When
    const statuses = issueWorkItems(items, [factory("core")]).map((r) => r.workItem.status);

    // Then
    expect(statuses).toEqual(["running", "needs-input", "done"]);
  });

  it("Given a work item whose factory GET /api/factories leaves out When listed under All Then it is still listed", () => {
    // Given
    const items = [wire("1", { factory: "core" }), wire("2", { factory: "gone" })];
    const factories = [factory("core")];

    // When
    const rows = floorIssueRows(issueWorkItems(items, factories), "all");

    // Then
    expect(rows.map((r) => r.workItem.id).sort()).toEqual(["1", "2"]);
  });

  it("Given a work item from issue 12 When adapted Then it is tagged with its factory and numbered 12", () => {
    // Given
    const items = [wire("12", { factory: "web" })];

    // When
    const [row] = issueWorkItems(items, [factory("web")]);

    // Then
    expect([row?.factory, row?.workItem.number]).toEqual(["web", 12]);
  });

  it("Given Go's work item C-42 When adapted Then the row's ref is its id C-42", () => {
    // Given
    const items = [wire("C-42", { issue: 42 })];

    // When
    const [row] = issueWorkItems(items, [factory("core")]);

    // Then
    expect(row?.workItem.ref).toBe("C-42");
  });

  it("Given a work item from issue 42 of o/r When adapted Then it links to that GitHub issue", () => {
    // Given
    const items = [wire("C-42", { issue: 42, repo: "o/r" })];

    // When
    const [row] = issueWorkItems(items, [factory("core")]);

    // Then
    expect(row?.workItem.links).toEqual([{ tracker: "github", key: "o/r#42", url: "https://github.com/o/r/issues/42" }]);
  });

  it("Given a scheduled work item When adapted Then it has no issue number and no tracker links", () => {
    // Given
    const items = [wire("9", { issue: 0, scheduledBy: "triage" })];

    // When
    const [row] = issueWorkItems(items, [factory("core")]);

    // Then
    expect([row?.workItem.number, row?.workItem.links]).toEqual([undefined, []]);
  });

  it("Given a work item held for its merged PR on GitHub When adapted Then it needs the person with that PR", () => {
    // Given
    const items = [wire("4", { status: "needs-input", waitingOn: "github", waitingFor: "pr_merged", waitingPr: 40 })];

    // When
    const [row] = issueWorkItems(items, [factory("core")]);

    // Then
    expect([pillOf(row!.workItem), row?.workItem.waitingOn, row?.workItem.waitingPr]).toEqual(["need", "github", 40]);
  });

  it("Given a running work item with an open PR When adapted Then that PR is its one open pull request", () => {
    // Given
    const items = [wire("5", { pr: { number: 51, url: "https://github.com/o/r/pull/51" } })];

    // When
    const [row] = issueWorkItems(items, [factory("core")]);

    // Then
    expect(row?.workItem.pullRequests).toEqual([{ number: 51, title: "", url: "https://github.com/o/r/pull/51", merged: false, spec: false }]);
  });

  it("Given a work item at code_review When adapted Then its current station is titled Code review", () => {
    // Given
    const items = [wire("6", { station: "code_review" })];

    // When
    const [row] = issueWorkItems(items, [factory("core")]);

    // Then
    expect([row?.workItem.currentStation, row?.workItem.currentTitle]).toEqual(["code_review", "Code review"]);
  });

  it("Given a work item started at a time When adapted Then it has been at its station since then", () => {
    // Given
    const items = [wire("8", { startedAt: "2026-12-01T10:00:00Z" })];

    // When
    const [row] = issueWorkItems(items, [factory("core")]);

    // Then
    expect(row?.workItem.since).toBe(Date.UTC(2026, 11, 1, 10));
  });
});

describe("issueWorkItems in the Inbox", () => {
  const core = factory("core", { stations: [{ name: "build", kind: "agent" }, { name: "ux_probe", kind: "agent" }] });

  it("Given a needs-input work item the person has replied to When the Inbox is derived Then it is not listed", () => {
    // Given
    const items = [wire("7", { status: "needs-input", replied: true })];

    // When
    const listed = inboxItems(issueWorkItems(items, [core]));

    // Then
    expect(listed).toEqual([]);
  });

  it("Given a running work item whose spawn at ux_probe asks the person When the Inbox is derived Then the line names Ux probe", () => {
    // Given
    const items = [wire("7", { title: "Prorate", status: "running", agentNumber: 1, askingStation: "ux_probe" })];

    // When
    const [item] = inboxItems(issueWorkItems(items, [core]));

    // Then
    expect(item?.line).toBe("Prorate is waiting for your answer to Ux probe.");
  });

  it("Given a needs-input work item whose own agent asks When the Inbox is derived Then the line names no station", () => {
    // Given
    const items = [wire("7", { title: "Prorate", status: "needs-input", agentNumber: 1 })];

    // When
    const [item] = inboxItems(issueWorkItems(items, [core]));

    // Then
    expect(item?.line).toBe("Prorate is waiting for your answer.");
  });
});

describe("issueFloors", () => {
  it("Given a Go factory with an agent and a wait station When adapted Then it is a floor with its key, name, colour and stations", () => {
    // Given
    const factories = [factory("core", { name: "Core", color: "#f00", stations: [{ name: "build", kind: "agent" }, { name: "spec_review", kind: "wait" }] })];

    // When
    const floors = issueFloors(factories);

    // Then
    expect(floors).toEqual([
      {
        key: "core",
        name: "Core",
        color: "#f00",
        stations: [
          { name: "build", title: "Build", agent: true },
          { name: "spec_review", title: "Spec review", agent: false },
        ],
      },
    ]);
  });
});
