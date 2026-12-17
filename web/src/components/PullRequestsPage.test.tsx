import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import type { PullRequestRow } from "../lib/pullRequests";
import type { WorkItemWire } from "../types";
import { PullRequestsPage } from "./PullRequestsPage";

afterEach(cleanup);

const NOW = Date.parse("2026-12-03T12:00:00Z");

function row(id: string, number: number, state: PullRequestRow["state"], startedAt: string): PullRequestRow {
  const workItem: WorkItemWire = {
    id, issue: 1, title: `Work item ${id}`, repo: "acme/billing", factory: "full", station: "merge", status: "done", startedAt,
  };
  const pr = { number, url: `https://github.com/acme/billing/pull/${number}` };
  return { pr, workItem, state, since: Date.parse(startedAt) };
}

test("Given two PR rows When the page renders Then each row shows its repo, number, state and age in the given order", () => {
  // Given
  const rows = [row("w-2", 58, "needs-you", "2026-12-03T09:00:00Z"), row("w-1", 41, "open", "2026-12-01T12:00:00Z")];

  // When
  render(<PullRequestsPage rows={rows} now={NOW} />);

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

test("Given a merged PR row When the page renders Then its state reads Merged", () => {
  // Given
  const rows = [row("w-3", 60, "merged", "2026-12-03T09:00:00Z")];

  // When
  render(<PullRequestsPage rows={rows} now={NOW} />);

  // Then
  expect(screen.getByTestId("pr-state-w-3").textContent).toBe("Merged");
});

test("Given a PR row When the page renders Then it links to the PR on GitHub in a new tab and to its work item", () => {
  // Given
  const rows = [row("w-2", 58, "open", "2026-12-03T09:00:00Z")];

  // When
  render(<PullRequestsPage rows={rows} now={NOW} />);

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
  render(<PullRequestsPage rows={rows} now={NOW} />);

  // Then
  expect(screen.getByTestId("prs-empty").textContent).toBe("No pull requests yet.");
});
