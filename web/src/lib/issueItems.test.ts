import { cleanup, render, screen } from "@testing-library/react";
import { createElement } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { PullRequestsPage } from "../components/PullRequestsPage";
import type { FactoryWire, MapEdgeWire, MapStationWire, WorkItemWire } from "../types";
import { inboxItems } from "./inbox";
import { buildingFloors, floorSnapshot, issueFloors, issueWorkItems } from "./issueItems";
import { floorIssueRows, issueReason, mergedPullRequest, openPullRequest, pillOf } from "./issues";
import { PRS_START } from "./pullRequests";

afterEach(cleanup);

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

  it("Given a work item from Jira's ABC-7 When adapted Then it links to that ticket", () => {
    // Given
    const ticket = { tracker: "jira", key: "ABC-7", url: "https://example.atlassian.net/browse/ABC-7" };
    const items = [wire("C-7", { issue: 0, ticket })];

    // When
    const [row] = issueWorkItems(items, [factory("core")]);

    // Then
    expect(row?.workItem.links).toEqual([ticket]);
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

  it("Given a work item held for a sign-in to an MCP server When adapted Then it needs the person and its line names the command", () => {
    // Given
    const items = [wire("4", { status: "needs-input", waitingOn: "sign_in", waitingFor: "mcp_sign_in", waitingServer: "sentry" })];

    // When
    const [row] = issueWorkItems(items, [factory("core")]);

    // Then
    expect([pillOf(row!.workItem), issueReason(row!.workItem)]).toEqual([
      "need", "Waiting for a sign-in to MCP server sentry: run schematicx mcp connect sentry",
    ]);
  });

  it("Given a work item held while its PR's checks run When adapted Then nobody is asked and its line names the checks", () => {
    // Given
    const items = [wire("4", { status: "needs-input", waitingOn: "github", waitingFor: "pr_settled", waitingPr: 40 })];

    // When
    const rows = issueWorkItems(items, [factory("core")]);

    // Then
    const [row] = rows;
    expect([pillOf(row!.workItem), issueReason(row!.workItem), inboxItems(rows).length]).toEqual([
      null, "Waiting for the checks on PR #40", 0,
    ]);
  });

  it("Given a work item held for the person's approval of its PR When adapted Then it keeps what it waits for", () => {
    // Given
    const items = [wire("4", { status: "needs-input", waitingOn: "github", waitingFor: "person_approval", waitingPr: 40 })];

    // When
    const [row] = issueWorkItems(items, [factory("core")]);

    // Then
    expect([row?.workItem.waitingFor, row?.workItem.waitingPr]).toEqual(["person_approval", 40]);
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

describe("issueWorkItems with pull requests", () => {
  const withSpecAndBuild = () =>
    wire("7", {
      pr: { number: 141, url: "https://github.com/o/r/pull/141" },
      pullRequests: [
        { number: 18, url: "https://github.com/o/r/pull/18", title: "Spec for prorating", merged: true, spec: true },
        { number: 141, url: "https://github.com/o/r/pull/141", title: "Fix crash", merged: false, spec: false, additions: 214, deletions: 38 },
      ],
    });

  it("Given a wire item with a merged spec PR #18 and an open PR #141 When adapted Then it has both as pull request links", () => {
    // Given
    const items = [withSpecAndBuild()];

    // When
    const [row] = issueWorkItems(items, [factory("core")]);

    // Then
    expect(row?.workItem.pullRequests).toEqual([
      { number: 18, title: "Spec for prorating", url: "https://github.com/o/r/pull/18", merged: true, spec: true, additions: null, deletions: null },
      { number: 141, title: "Fix crash", url: "https://github.com/o/r/pull/141", merged: false, spec: false, additions: 214, deletions: 38 },
    ]);
  });

  it("Given a wire item with a merged spec PR #18 and an open PR #141 When the Pull requests page shows Status All Then both rows list and #141 reads +214 −38", () => {
    // Given
    const workItems = issueWorkItems([withSpecAndBuild()], [factory("core")]);

    // When
    render(
      createElement(PullRequestsPage, {
        workItems,
        floors: [{ key: "core", name: "core", color: "#888" }],
        route: { ...PRS_START, status: "all" },
        onRoute: () => {},
        onSelect: () => {},
      }),
    );

    // Then
    const rows = [...document.querySelectorAll("[data-testid^='pr-row-']")].map((el) => el.getAttribute("data-testid")!);
    expect(rows.sort()).toEqual(["pr-row-141", "pr-row-18"]);
    const row = screen.getByTestId("pr-row-141");
    expect([row.querySelector(".diff-add")?.textContent, row.querySelector(".diff-del")?.textContent]).toEqual(["+214", "−38"]);
  });

  it("Given a merged spec PR #18 and an open build PR #141 When the Issues page picks a PR Then the open one is #141 and no build PR is merged yet", () => {
    // Given
    const [row] = issueWorkItems([withSpecAndBuild()], [factory("core")]);

    // When
    const picked = row && [openPullRequest(row.workItem), mergedPullRequest(row.workItem)];

    // Then
    expect(picked).toEqual([141, 18]);
  });

  it("Given a wire item with only pr When adapted Then it has one build PR link without a title", () => {
    // Given
    const items = [wire("7", { pr: { number: 12, url: "u", merged: true } })];

    // When
    const [row] = issueWorkItems(items, [factory("core")]);

    // Then
    expect(row?.workItem.pullRequests).toEqual([{ number: 12, title: "", url: "u", merged: true, spec: false }]);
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
    expect(item?.line).toBe("Ux probe · Waiting for your reply");
  });

  it.each([
    { name: "the core factory", factories: [core] },
    { name: "no factory", factories: [] },
  ])("Given a work item held while its checks run whose spawn at ux_probe asks the person and $name is known When the Inbox is derived Then it names Ux probe", ({ factories }) => {
    // Given
    const items = [wire("7", {
      title: "Prorate", status: "needs-input", agentNumber: 1, waitingOn: "github", waitingFor: "pr_settled", waitingPr: 40,
      askingStation: "ux_probe",
    })];

    // When
    const [item] = inboxItems(issueWorkItems(items, factories));

    // Then
    expect(item?.line).toBe("Ux probe · Waiting for your reply");
  });

  it("Given a needs-input work item whose own agent asks When the Inbox is derived Then the line names its own station", () => {
    // Given
    const items = [wire("7", { title: "Prorate", status: "needs-input", agentNumber: 1 })];

    // When
    const [item] = inboxItems(issueWorkItems(items, [core]));

    // Then
    expect(item?.line).toBe("Build · Waiting for your reply");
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

describe("buildingFloors", () => {
  it("Given two factories and work items on core and on a removed factory When adapted Then each floor holds its stations and only its own work items", () => {
    // Given
    const factories = [factory("bugs", { stations: [{ name: "triage", kind: "agent" }] }), factory("core", { stations: [{ name: "build", kind: "agent" }, { name: "merged", kind: "wait" }] })];
    const items = [wire("1"), wire("2", { factory: "gone" })];

    // When
    const { floors, snapshots } = buildingFloors(factories, items);

    // Then
    expect(floors.map((f) => f.key)).toEqual(["bugs", "core"]);
    expect(snapshots['bugs']).toEqual({ stations: [{ name: "triage", title: "Triage", agent: true }], workItems: [] });
    expect(snapshots['core']?.stations.map((s) => [s.name, s.agent])).toEqual([["build", true], ["merged", false]]);
    expect(snapshots['core']?.workItems.map((w) => w.id)).toEqual(["1"]);
  });
});

describe("floorSnapshot", () => {
  const mapStation = (name: string, patch: Partial<MapStationWire> = {}): MapStationWire => ({ name, title: name, kind: "agent", spawned: 0, ...patch });
  const next = (from: string, to: string, outcome?: string): MapEdgeWire => ({ from, to, kind: "next", ...(outcome ? { outcome } : {}) });

  it("Given a station that starts on a label, a schedule and by hand When adapted Then it is an entry with those three triggers", () => {
    // Given
    const map = { stations: [mapStation("triage", { startsOn: { label: "factory:triage", schedule: "0 9 * * 1", manual: true } })], edges: [] };

    // When
    const snapshot = floorSnapshot("core", map, [], [factory("core")]);

    // Then
    expect(snapshot.stations[0]).toEqual({
      name: "triage",
      title: "triage",
      agent: true,
      entry: true,
      triggers: [{ kind: "issue", labels: ["factory:triage"] }, { kind: "schedule", schedule: "0 9 * * 1" }, { kind: "manual" }],
    });
  });

  it("Given a wait station When adapted Then it has no chat and keeps what it waits for", () => {
    // Given
    const map = { stations: [mapStation("spec_review", { kind: "wait", waitsFor: "spec_pr_approved" })], edges: [] };

    // When
    const snapshot = floorSnapshot("core", map, [], [factory("core")]);

    // Then
    expect(snapshot.stations[0]).toEqual({ name: "spec_review", title: "spec_review", agent: false, waitsFor: "spec_pr_approved" });
  });

  it("Given a next line to the end and a spawn line When adapted Then the end is the Done card and the spawn line is left out", () => {
    // Given
    const map = { stations: [mapStation("build"), mapStation("review")], edges: [next("build", "end", "merged"), { from: "build", to: "review", kind: "spawn" as const }] };

    // When
    const snapshot = floorSnapshot("core", map, [], [factory("core")]);

    // Then
    expect(snapshot.edges).toEqual([{ from: "build", to: "end", outcome: "merged" }]);
    expect(snapshot.final).toEqual({ name: "end", title: "Done" });
  });

  it("Given work items on core and on bugs When core is adapted Then only core's are its work items", () => {
    // Given
    const items = [wire("1", { factory: "core" }), wire("2", { factory: "bugs" })];

    // When
    const snapshot = floorSnapshot("core", { stations: [], edges: [] }, items, [factory("core"), factory("bugs")]);

    // Then
    expect(snapshot.workItems.map((t) => t.id)).toEqual(["1"]);
  });
});
