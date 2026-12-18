import { cleanup, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { showFloors } from "../components/IssuesPage.testkit";
import type { FactoryWire, WorkItemWire } from "../types";
import { issueFloors, issueWorkItems } from "./issueItems";

afterEach(cleanup);

const CORE: FactoryWire = {
  key: "core", name: "Core", letter: "C", color: "#888", stations: [{ name: "build", kind: "agent" }, { name: "review", kind: "agent" }], pendingEdits: [],
};

const wire = (id: string, patch: Partial<WorkItemWire> = {}): WorkItemWire => ({
  id, issue: 1, title: `Item ${id}`, repo: "o/r", factory: "core", station: "build", status: "running", startedAt: "2026-12-01T10:00:00Z", ...patch,
});

const showWire = (items: WorkItemWire[], pill: "all" | "fail" | "run" | "done" = "all") =>
  showFloors(issueWorkItems(items, [CORE]), issueFloors([CORE]), pill);

const row = (id: string) => screen.getByTestId(`issue-row-core-${id}`);

describe("Issues rows from Go's work items", () => {
  it("Given a failed work item with its reason When listed Then its second line reads the station and the reason", () => {
    // Given
    const items = [wire("C-1", { status: "failed", failReason: "npm test exited with code 1", agentNumber: 1 })];

    // When
    showWire(items, "fail");

    // Then
    expect(row("C-1").querySelector(".is-sub")?.textContent).toBe("Build · npm test exited with code 1");
  });

  it("Given a running work item with an open PR When listed Then it shows the PR number on its right", () => {
    // Given
    const items = [wire("C-2", { pr: { number: 42, url: "https://github.com/o/r/pull/42" } })];

    // When
    showWire(items, "run");

    // Then
    expect(row("C-2").querySelector(".is-pr")?.textContent).toBe("#42");
  });

  it("Given a done work item with a merged PR When listed Then its second line names the merged PR", () => {
    // Given
    const items = [wire("C-3", { status: "done", pr: { number: 7, url: "https://github.com/o/r/pull/7", merged: true } })];

    // When
    showWire(items, "done");

    // Then
    expect(row("C-3").querySelector(".is-sub")?.textContent).toBe("Merged PR #7");
  });

  it("Given a work item whose current station runs its second agent When listed Then the agent reads as the station's second", () => {
    // Given
    const items = [wire("C-4", { station: "review", agentNumber: 2 })];

    // When
    showWire(items, "run");

    // Then
    expect(row("C-4").querySelector(".is-sub")?.textContent).toBe("Review (2) · Working");
  });

  it("Given a work item whose agent has two spawns out When listed Then it reads waiting on 2 at the spawns' station", () => {
    // Given
    const items = [wire("C-5", { agentNumber: 1, spawnStations: ["review", "review"] })];

    // When
    showWire(items, "run");

    // Then
    expect(row("C-5").querySelector(".is-sub")?.textContent).toBe("Build · waiting on 2 at Review");
  });
});
