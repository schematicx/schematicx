import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import type { InboxRow } from "../lib/inbox";
import type { FactoryWire, WorkItemWire } from "../types";
import { InboxPage } from "./InboxPage";

afterEach(cleanup);

const NOW = Date.parse("2026-12-03T12:00:00Z");

const FULL: FactoryWire = { key: "full", name: "Full", letter: "F", color: "rgb(10, 140, 90)", stations: [], pendingEdits: [] };

function row(id: string, issue: number, line: string, startedAt: string, factory = "full"): InboxRow {
  const workItem: WorkItemWire = {
    id, issue, title: `Work item ${id}`, repo: "acme/billing", factory, station: "Build", status: "failed", startedAt,
  };
  return { workItem, line, since: Date.parse(startedAt) };
}

test("Given two inbox rows When the page renders Then each row shows its issue number, title, line and age in the given order", () => {
  // Given
  const rows = [
    row("w-2", 58, "Work item w-2 stopped at Build.", "2026-12-03T09:00:00Z"),
    row("w-1", 41, "Work item w-1 is waiting for your answer.", "2026-12-01T12:00:00Z"),
  ];

  // When
  render(<InboxPage rows={rows} factories={[FULL]} query="" onQuery={() => {}} now={NOW} />);

  // Then
  const shown = within(screen.getByTestId("inbox-list"))
    .getAllByTestId(/^inbox-row-/)
    .map((r) => [r.querySelector(".ib-title")?.textContent, within(r).getByTestId(/^inbox-line-/).textContent, within(r).getByTestId(/^inbox-age-/).textContent]);
  expect(shown).toEqual([
    ["#58 Work item w-2", "Work item w-2 stopped at Build.", "3h ago"],
    ["#41 Work item w-1", "Work item w-1 is waiting for your answer.", "2d ago"],
  ]);
});

test("Given an inbox row When the page renders Then the row links to its work item", () => {
  // Given
  const rows = [row("w-7", 119, "Work item w-7 stopped at Build.", "2026-12-03T09:00:00Z")];

  // When
  render(<InboxPage rows={rows} factories={[FULL]} query="" onQuery={() => {}} now={NOW} />);

  // Then
  expect(screen.getByTestId("inbox-row-w-7").getAttribute("href")).toBe("#work-item/w-7");
});

test("Given no inbox rows When the page renders Then it says Nothing waiting for you and lists no rows", () => {
  // Given
  const rows: InboxRow[] = [];

  // When
  render(<InboxPage rows={rows} factories={[FULL]} query="" onQuery={() => {}} now={NOW} />);

  // Then
  expect(screen.getByTestId("inbox-empty").textContent).toBe("Nothing waiting for you.");
  expect(screen.queryAllByTestId(/^inbox-row-/)).toEqual([]);
});

test("Given one inbox row When the page renders Then the empty state does not show", () => {
  // Given
  const rows = [row("w-7", 119, "Work item w-7 stopped at Build.", "2026-12-03T09:00:00Z")];

  // When
  render(<InboxPage rows={rows} factories={[FULL]} query="" onQuery={() => {}} now={NOW} />);

  // Then
  expect(screen.queryByTestId("inbox-empty")).toBeNull();
});

test("Given a row of factory full When the page renders Then its icon shows Full's letter on Full's colour", () => {
  // Given
  const rows = [row("w-7", 119, "Work item w-7 stopped at Build.", "2026-12-03T09:00:00Z", "full")];

  // When
  render(<InboxPage rows={rows} factories={[FULL]} query="" onQuery={() => {}} now={NOW} />);

  // Then
  const icon = within(screen.getByTestId("inbox-row-w-7")).getByTestId("inbox-factory-w-7");
  expect([icon.textContent, icon.style.background]).toEqual(["F", "rgb(10, 140, 90)"]);
});

test("Given a row whose factory is not in the list When the page renders Then its icon falls back to the key's first letter with no colour", () => {
  // Given
  const rows = [row("w-8", 120, "Work item w-8 stopped at Build.", "2026-12-03T09:00:00Z", "bugs")];

  // When
  render(<InboxPage rows={rows} factories={[FULL]} query="" onQuery={() => {}} now={NOW} />);

  // Then
  const icon = screen.getByTestId("inbox-factory-w-8");
  expect([icon.textContent, icon.style.background]).toEqual(["B", ""]);
});

test("Given a search with no matching rows When the page renders Then it says no work items match the search instead of nothing waiting", () => {
  // Given
  const rows: InboxRow[] = [];

  // When
  render(<InboxPage rows={rows} factories={[FULL]} query=" zzz " onQuery={() => {}} now={NOW} />);

  // Then
  expect(screen.getByTestId("inbox-empty").textContent).toBe("No work items match “zzz”");
});

test("Given the inbox When the person types in the search field Then the page hands on the typed text", () => {
  // Given
  const typed: string[] = [];
  render(<InboxPage rows={[]} factories={[FULL]} query="" onQuery={(q) => typed.push(q)} now={NOW} />);

  // When
  fireEvent.change(screen.getByRole("textbox", { name: "Search the inbox" }), { target: { value: "csv" } });

  // Then
  expect(typed).toEqual(["csv"]);
});
