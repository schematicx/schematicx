import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createSnapshotApi, type FakeEventStream } from "./fixtures/workItemsStreams";
import { App } from "./App";
import type { StreamFactory } from "./lib/feed";
import { strictFetch } from "./lib/strictFetch";
import type { FactoryWire, WorkItemsResponse, WorkItemWire } from "./types";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  window.location.hash = "";
});

const silentStreams: StreamFactory = () => ({ onopen: null, onmessage: null, onerror: null, close: () => {} });

const item = (id: string, patch: Partial<WorkItemWire> = {}): WorkItemWire => ({
  id, issue: Number(id.slice(2)), title: `Item ${id}`, repo: "acme/app", factory: "core", station: "build", status: "running", startedAt: "2026-12-01T10:00:00Z", ...patch,
});

const CORE: FactoryWire = {
  key: "core", name: "Core", letter: "C", color: "#f80", stations: [{ name: "build", kind: "agent" }, { name: "review", kind: "agent" }], pendingEdits: [],
};

const ITEMS: WorkItemWire[] = [
  item("w-1", { title: "Snap guides between frames", status: "failed" }),
  item("w-2", { title: "Fix the snapshot export", status: "failed", startedAt: "2026-12-01T11:00:00Z" }),
  item("w-3", { title: "Prorate seat changes", status: "failed", startedAt: "2026-12-01T12:00:00Z" }),
  item("w-4", { title: "Snap to grid", status: "running", startedAt: "2026-12-01T13:00:00Z" }),
  item("w-5", { title: "Persist layouts", status: "needs-input", station: "review", startedAt: "2026-12-01T14:00:00Z" }),
  item("w-6", { title: "Rename the invoice tab", status: "done", factory: "gone", startedAt: "2026-12-01T15:00:00Z" }),
];

// Renders App on `hash` over a server that has `items` in the core factory, and waits for the Issues page.
async function openIssues(
  hash: string,
  items: WorkItemWire[] = ITEMS,
  github: WorkItemsResponse["github"] = { ok: true },
  more: Partial<WorkItemsResponse> = {},
  opened: FakeEventStream[] = [],
) {
  window.location.hash = hash;
  const list: WorkItemsResponse = { items, repos: ["acme/app"], factoryLabel: "factory:core", triggerLabel: "ready", github, ...more };
  const routes = {
    "GET /api/session": { status: 204 },
    "GET /api/work-items": { status: 200, body: list },
    "GET /api/factories": { status: 200, body: [CORE] },
  };
  render(<App api={createSnapshotApi(strictFetch(routes), silentStreams, opened)} />);
  await screen.findByTestId("page-issues");
  return list;
}

// Rows are `issue-row-<floor>-<id>`.
const listed = () => screen.queryAllByTestId(/^issue-row-/).map((row) => row.dataset['testid']!);

describe("the Issues list", () => {
  it("Given failed work items When #issues/state=fail/q=snap opens Then only the failed ones whose title has snap are listed", async () => {
    // Given
    const hash = "#issues/state=fail/q=snap";

    // When
    await openIssues(hash);

    // Then
    await waitFor(() => expect(listed().sort()).toEqual(["issue-row-core-w-1", "issue-row-core-w-2"]));
  });

  it("Given #issues When Needs you is chosen in the Status menu Then the hash becomes #issues/state=need", async () => {
    // Given
    await openIssues("#issues");
    fireEvent.click(screen.getByTestId("issues-status"));

    // When
    fireEvent.click(await screen.findByTestId("issues-status-need"));

    // Then
    expect(window.location.hash).toBe("#issues/state=need");
  });

  it("Given Failed just chosen on #issues When a search is typed before the hashchange fires Then the hash keeps Failed and adds the search", async () => {
    // Given
    await openIssues("#issues");
    fireEvent.click(screen.getByTestId("issues-status"));
    fireEvent.click(await screen.findByTestId("issues-status-fail"));

    // When
    fireEvent.change(screen.getByTestId("issues-search"), { target: { value: "snap" } });

    // Then
    expect(window.location.hash).toBe("#issues/state=fail/q=snap");
  });

  it("Given a floor key no factory has When #issues/floor=nope opens Then the Floor picker reads All and every work item is listed", async () => {
    // Given
    const hash = "#issues/floor=nope";

    // When
    await openIssues(hash);

    // Then
    await waitFor(() => expect(listed()).toHaveLength(ITEMS.length));
    expect(screen.getByTestId("issues-floor").textContent).toBe("Floor All▾");
  });

  it("Given a work item whose factory GET /api/factories leaves out When #issues opens Then it is still listed", async () => {
    // Given
    const items = [item("w-6", { factory: "gone" })];

    // When
    await openIssues("#issues", items);

    // Then
    await waitFor(() => expect(listed()).toContain("issue-row-gone-w-6"));
  });

  it("Given the Issues list When a row is clicked Then that work item opens with the way back to the Issues list", async () => {
    // Given
    await openIssues("#issues");

    // When
    fireEvent.click(await screen.findByTestId("issue-row-core-w-5"));

    // Then
    expect(window.location.hash).toBe("#work-item/w-5/back=issues");
  });

  it("Given #issues When a search is typed Then the hash holds it and no history entry is added", async () => {
    // Given
    await openIssues("#issues");
    const entries = window.history.length;

    // When
    fireEvent.change(screen.getByTestId("issues-search"), { target: { value: "snap" } });

    // Then
    expect([window.location.hash, window.history.length]).toEqual(["#issues/q=snap", entries]);
  });

  it("Given a title that looks like markup When listed Then it shows as text and creates no element", async () => {
    // Given
    const items = [item("w-9", { title: "<img src=x onerror=alert(1)> **bold**" })];

    // When
    await openIssues("#issues", items);

    // Then
    expect((await screen.findByTestId("issue-row-core-w-9")).textContent).toContain("<img src=x onerror=alert(1)> **bold**");
    expect(document.querySelector("img")).toBeNull();
  });
});

describe("the Work items address", () => {
  it("Given a link of Go's earlier Issues page to factory core When #issues/factory=core opens Then only core's work items are listed", async () => {
    // Given
    const hash = "#issues/factory=core";

    // When
    await openIssues(hash);

    // Then
    await waitFor(() => expect(listed()).toHaveLength(ITEMS.length - 1));
    expect(listed()).not.toContain("issue-row-gone-w-6");
  });

  it("Given work items titled with snap When #work-items/q=snap opens Then the Issues page is searched for snap at #issues/q=snap", async () => {
    // Given
    const hash = "#work-items/q=snap";

    // When
    await openIssues(hash);

    // Then
    await waitFor(() => expect(window.location.hash).toBe("#issues/q=snap"));
    expect(screen.getByTestId<HTMLInputElement>("issues-search").value).toBe("snap");
    expect(listed().sort()).toEqual(["issue-row-core-w-1", "issue-row-core-w-2", "issue-row-core-w-4"]);
  });

  it("Given the search focused on #work-items When a first character is typed and the hash moves to #issues Then the search keeps focus", async () => {
    // Given
    await openIssues("#work-items");
    const search = screen.getByTestId<HTMLInputElement>("issues-search");
    search.focus();

    // When
    fireEvent.change(search, { target: { value: "s" } });
    await waitFor(() => expect(window.location.hash).toBe("#issues/q=s"));

    // Then
    await waitFor(() => expect(document.activeElement).toBe(screen.getByTestId("issues-search")));
    expect(screen.getByTestId("issues-search")).toBe(search);
  });

  it("Given a page the client does not know When #nope opens Then the Issues page lists every work item", async () => {
    // Given
    const hash = "#nope";

    // When
    await openIssues(hash);

    // Then
    await waitFor(() => expect(listed()).toHaveLength(ITEMS.length));
  });

  it("Given no work items at all When #work-items opens Then it says no work items yet, naming the labels, and lists no row", async () => {
    // Given
    const items: WorkItemWire[] = [];

    // When
    await openIssues("#work-items", items);

    // Then
    const how = (await screen.findByTestId("work-items-empty")).textContent;
    expect([how.includes("No work items yet"), how.includes("factory:core"), how.includes("acme/app"), listed()]).toEqual([true, true, true, []]);
  });

  it("Given GitHub unreadable When #work-items opens Then the GitHub error shows above the rows, which are still listed", async () => {
    // Given
    const github: WorkItemsResponse["github"] = { ok: false, error: { tool: "gh", fix: "gh auth login" } };

    // When
    await openIssues("#work-items", ITEMS, github);

    // Then
    const error = await screen.findByTestId("work-items-github-error");
    expect(error.textContent).toBe("GitHub can’t be read, so new issues won’t be picked up: gh is not signed in. Run gh auth login in a terminal.");
    await waitFor(() => expect(listed()).toHaveLength(ITEMS.length));
    expect(error.compareDocumentPosition(screen.getByTestId("issues-list")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("Given Jira's access refused When #work-items opens Then the Jira banner names the variable and its fix above the rows", async () => {
    // Given
    const jira = { ok: false, error: { tool: "JIRA_AUTHORIZATION", fix: "set JIRA_AUTHORIZATION to a valid Jira access" } };

    // When
    await openIssues("#work-items", ITEMS, { ok: true }, { jira });

    // Then
    const banner = await screen.findByTestId("work-items-jira-error");
    expect(banner.textContent).toBe(
      "Some or all Jira projects can’t be read, so new Jira tickets may not be picked up (JIRA_AUTHORIZATION). To fix it, set JIRA_AUTHORIZATION to a valid Jira access.",
    );
    await waitFor(() => expect(listed()).toHaveLength(ITEMS.length));
    expect(screen.queryByTestId("work-items-github-error")).toBeNull();
  });

  it("Given one Jira project's search rejected When #work-items opens Then the Jira banner names it without saying all intake stopped", async () => {
    // Given
    const jira = { ok: false, error: { tool: "Jira project ABC", fix: "check that the project is there" } };

    // When
    await openIssues("#work-items", ITEMS, { ok: true }, { jira });

    // Then
    const banner = await screen.findByTestId("work-items-jira-error");
    expect(banner.textContent).toBe(
      "Some or all Jira projects can’t be read, so new Jira tickets may not be picked up (Jira project ABC). To fix it, check that the project is there.",
    );
  });

  it("Given Jira read When #work-items opens Then no Jira banner shows", async () => {
    // Given
    const jira = { ok: true };

    // When
    await openIssues("#work-items", ITEMS, { ok: true }, { jira });

    // Then
    await waitFor(() => expect(listed()).toHaveLength(ITEMS.length));
    expect(screen.queryByTestId("work-items-jira-error")).toBeNull();
  });

  it("Given a repository GitHub can't read When #work-items opens Then a red line names it and says what to check, and the rows are still listed", async () => {
    // Given
    const more = { unreadableRepos: ["example/example"] };

    // When
    await openIssues("#work-items", ITEMS, { ok: true }, more);

    // Then
    const line = await screen.findByTestId("work-items-unreadable-repos");
    expect([line.getAttribute("role"), line.textContent]).toEqual([
      "alert",
      "Can’t read example/example, so its new issues won’t be picked up. Check the name, and that your GitHub key has access to it.",
    ]);
    await waitFor(() => expect(listed()).toHaveLength(ITEMS.length));
  });

  it("Given two configured repositories and one GitHub can't read When #work-items opens Then the red line names only that one", async () => {
    // Given
    const more = { repos: ["acme/app", "acme/gone"], unreadableRepos: ["acme/gone"] };

    // When
    await openIssues("#work-items", ITEMS, { ok: true }, more);

    // Then
    const line = await screen.findByTestId("work-items-unreadable-repos");
    expect([...line.querySelectorAll("code")].map((code) => code.textContent)).toEqual(["acme/gone"]);
  });

  it("Given two repositories GitHub can't read When #work-items opens Then the one red line names both", async () => {
    // Given
    const more = { unreadableRepos: ["a/b", "c/d"] };

    // When
    await openIssues("#work-items", ITEMS, { ok: true }, more);

    // Then
    expect((await screen.findByTestId("work-items-unreadable-repos")).textContent).toBe(
      "Can’t read a/b and c/d, so their new issues won’t be picked up. Check the name, and that your GitHub key has access to them.",
    );
  });

  it("Given the red line naming a repository When the stream sends no unreadable repositories Then the line goes without a reload", async () => {
    // Given
    const opened: FakeEventStream[] = [];
    const list = await openIssues("#work-items", ITEMS, { ok: true }, { unreadableRepos: ["example/example"] }, opened);
    await screen.findByTestId("work-items-unreadable-repos");

    // When
    act(() => opened.at(-1)!.emit("work-items", { ...list, unreadableRepos: [] }));

    // Then
    await waitFor(() => expect(screen.queryByTestId("work-items-unreadable-repos")).toBeNull());
    expect(listed()).toHaveLength(ITEMS.length);
  });

  it("Given the red line naming a repository When the stream sends a GitHub problem with that repository still listed Then only the GitHub warning shows", async () => {
    // Given
    const opened: FakeEventStream[] = [];
    const list = await openIssues("#work-items", ITEMS, { ok: true }, { unreadableRepos: ["example/example"] }, opened);
    await screen.findByTestId("work-items-unreadable-repos");

    // When
    const github = { ok: false, error: { tool: "GitHub", fix: "Wait for the rate limit to reset." } };
    act(() => opened.at(-1)!.emit("work-items", { ...list, github }));

    // Then
    await screen.findByTestId("work-items-github-error");
    expect(screen.queryByTestId("work-items-unreadable-repos")).toBeNull();
  });

  it.each([
    [{ ok: false, error: { tool: "gh", fix: "gh auth login" } }, [true, false]],
    [{ ok: true }, [false, false]],
  ] as const)("Given github %j and no unreadable repositories When #work-items opens Then the GitHub warning shows %j and the repository line does not", async (github, want) => {
    // Given
    const more = { unreadableRepos: [] };

    // When
    await openIssues("#work-items", ITEMS, github, more);

    // Then
    await waitFor(() => expect(listed()).toHaveLength(ITEMS.length));
    expect([screen.queryByTestId("work-items-github-error") !== null, screen.queryByTestId("work-items-unreadable-repos") !== null]).toEqual(want);
  });
});
