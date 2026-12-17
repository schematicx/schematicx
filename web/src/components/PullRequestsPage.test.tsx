import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import type { PullRequestRow } from "../lib/pullRequests";
import { PULL_REQUESTS_START, type PullRequestsRoute } from "../lib/pullRequestsRoute";
import type { WorkItemWire } from "../types";
import { PullRequestsPage, type PullRequestFactory } from "./PullRequestsPage";

afterEach(cleanup);

const NOW = Date.parse("2026-12-03T12:00:00Z");

const FACTORIES: PullRequestFactory[] = [
  { key: "bugs", name: "Bugs", color: "red" },
  { key: "full", name: "Full", color: "green" },
];

function row(id: string, number: number, state: PullRequestRow["state"], startedAt: string, factory = "full"): PullRequestRow {
  const workItem: WorkItemWire = {
    id, issue: 1, title: `Work item ${id}`, repo: "acme/billing", factory, station: "merge", status: "done", startedAt,
    ...(state === "needs-you" ? { status: "needs-input", waitingOn: "github", waitingFor: "pr_merged", waitingPr: number } : {}),
  };
  const pr = { number, url: `https://github.com/acme/billing/pull/${number}` };
  return { pr, workItem, state, since: Date.parse(startedAt) };
}

function renderPage(rows: PullRequestRow[], route: Partial<PullRequestsRoute> = {}) {
  render(<PullRequestsPage rows={rows} factories={FACTORIES} route={{ ...PULL_REQUESTS_START, ...route }} onRoute={() => {}} now={NOW} />);
}

const listedIds = () => within(screen.getByTestId("pr-list")).queryAllByTestId(/^pr-row-/).map((r) => r.dataset.testid);

test("Given two PR rows When the page renders Then each row shows its repo, number, state and age in the given order", () => {
  // Given
  const rows = [row("w-2", 58, "needs-you", "2026-12-03T09:00:00Z"), row("w-1", 41, "open", "2026-12-01T12:00:00Z")];

  // When
  renderPage(rows);

  // Then
  const shown = within(screen.getByTestId("pr-list"))
    .getAllByTestId(/^pr-row-/)
    .map((r) => [
      r.querySelector(".pr-repo")?.textContent,
      within(r).getByTestId(/^pr-link-/).textContent,
      within(r).getByTestId(/^pr-state-/).textContent,
      within(r).getByTestId(/^pr-age-/).textContent,
    ]);
  expect(shown).toEqual([
    ["acme/billing", "#58", "Approved · waiting for you to merge", "3h ago"],
    ["acme/billing", "#41", "In review", "2d ago"],
  ]);
});

test.each([
  ["pr_merged", "Approved · waiting for you to merge"],
  ["person_approval", "Waiting for your approval"],
  ["person_reply", "Waiting for your reply"],
] as const)("Given a PR row held for %s When the page renders Then its state reads %s", (waitingFor, text) => {
  // Given
  const held = row("w-2", 58, "needs-you", "2026-12-03T09:00:00Z");
  const rows = [{ ...held, workItem: { ...held.workItem, waitingFor } }];

  // When
  renderPage(rows);

  // Then
  expect(screen.getByTestId("pr-state-w-2").textContent).toBe(text);
});

test("Given a merged PR row When the page renders Then its state reads Merged", () => {
  // Given
  const rows = [row("w-3", 60, "merged", "2026-12-03T09:00:00Z")];

  // When
  renderPage(rows, { status: "merged" });

  // Then
  expect(screen.getByTestId("pr-state-w-3").textContent).toBe("Merged");
});

test("Given a PR row When the page renders Then it links to the PR on GitHub in a new tab and to its work item", () => {
  // Given
  const rows = [row("w-2", 58, "open", "2026-12-03T09:00:00Z")];

  // When
  renderPage(rows);

  // Then
  const github = screen.getByTestId("pr-link-w-2");
  const workItem = screen.getByTestId("pr-work-item-w-2");
  expect([github.getAttribute("href"), github.getAttribute("target"), github.getAttribute("rel"), workItem.getAttribute("href")]).toEqual([
    "https://github.com/acme/billing/pull/58",
    "_blank",
    "noopener noreferrer",
    "#work-item/w-2",
  ]);
});

test("Given no PR rows When the page renders Then it says No pull requests yet.", () => {
  // Given
  const rows: PullRequestRow[] = [];

  // When
  renderPage(rows);

  // Then
  expect(screen.getByTestId("prs-empty").textContent).toBe("No pull requests yet.");
});

test("Given PRs in two factories When the route names one factory and a search Then only that factory's matching rows are listed", () => {
  // Given
  const rows = [
    row("w-3", 60, "open", "2026-12-03T09:00:00Z", "bugs"),
    row("w-2", 58, "open", "2026-12-02T09:00:00Z", "full"),
    row("w-1", 41, "open", "2026-12-01T09:00:00Z", "full"),
  ];

  // When
  renderPage(rows, { factory: "full", q: "#41" });

  // Then
  expect(listedIds()).toEqual(["pr-row-w-1"]);
});

test("Given PRs in two factories When the route names a factory no factory has Then every factory's rows are listed", () => {
  // Given
  const rows = [row("w-2", 58, "open", "2026-12-02T09:00:00Z", "bugs"), row("w-1", 41, "open", "2026-12-01T09:00:00Z", "full")];

  // When
  renderPage(rows, { factory: "nope" });

  // Then
  expect([listedIds(), screen.getByTestId("prs-factory").textContent]).toEqual([["pr-row-w-2", "pr-row-w-1"], "FactoryAll▾"]);
});

test("Given PRs in two factories When the Factory menu is open Then it lists All factories and each factory with its count of open PRs", () => {
  // Given
  const rows = [
    row("w-3", 60, "merged", "2026-12-03T09:00:00Z", "bugs"),
    row("w-2", 58, "open", "2026-12-02T09:00:00Z", "bugs"),
    row("w-1", 41, "needs-you", "2026-12-01T09:00:00Z", "full"),
  ];

  // When
  renderPage(rows, { factoryMenu: true });

  // Then
  const items = within(screen.getByTestId("prs-factory-menu")).getAllByRole("menuitemradio").map((item) => item.textContent);
  expect(items).toEqual(["All factories2✓", "Bugs1", "Full1"]);
});

test("Given PRs When a search matches none of them Then the page says No pull requests match and the search", () => {
  // Given
  const rows = [row("w-1", 41, "open", "2026-12-01T09:00:00Z")];

  // When
  renderPage(rows, { q: "zzz" });

  // Then
  expect(screen.getByTestId("prs-empty").textContent).toBe("No pull requests match “zzz”");
});

test("Given only merged PRs When the page lists the open ones Then it says No pull requests match", () => {
  // Given
  const rows = [row("w-1", 41, "merged", "2026-12-01T09:00:00Z")];

  // When
  renderPage(rows);

  // Then
  expect(screen.getByTestId("prs-empty").textContent).toBe("No pull requests match");
});
