import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { Shell } from "./Shell";

afterEach(() => {
  cleanup();
  window.location.hash = "";
});

function currentRows(): string[] {
  return [...screen.getByTestId("sidebar").querySelectorAll("a[aria-current=page]")].map((row) => row.getAttribute("data-testid") ?? "");
}

function goTo(hash: string) {
  act(() => {
    window.location.hash = hash;
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
}

test("Given the shell When it renders Then the sidebar has Overview, Work items, Issues, Pull requests, Activity, Metrics and Inbox rows, each linking to its page", () => {
  // Given
  const shell = <Shell>page</Shell>;

  // When
  render(shell);

  // Then
  const rows = [...screen.getByTestId("sidebar").querySelectorAll("a")].map((row) => [row.dataset.testid, row.textContent, row.getAttribute("href")]);
  expect(rows).toEqual([
    ["nav-overview", "Overview", "#overview"],
    ["nav-work-items", "Work items", "#work-items"],
    ["nav-issues", "Issues", "#issues"],
    ["nav-prs", "Pull requests", "#prs"],
    ["nav-activity", "Activity", "#activity"],
    ["nav-metrics", "Metrics", "#metrics"],
    ["nav-inbox", "Inbox", "#inbox"],
  ]);
});

test("Given a work item hash When the shell renders Then only the Work items row is current", () => {
  // Given
  window.location.hash = "#work-item/w-13";

  // When
  render(<Shell>page</Shell>);

  // Then
  expect(currentRows()).toEqual(["nav-work-items"]);
});

test("Given the Metrics hash When the shell renders Then only the Metrics row is current", () => {
  // Given
  window.location.hash = "#metrics/period=7d";

  // When
  render(<Shell>page</Shell>);

  // Then
  expect(currentRows()).toEqual(["nav-metrics"]);
});

test("Given the Pull requests hash When the shell renders Then only the Pull requests row is current", () => {
  // Given
  window.location.hash = "#prs";

  // When
  render(<Shell>page</Shell>);

  // Then
  expect(currentRows()).toEqual(["nav-prs"]);
});

test("Given the Activity hash When the shell renders Then only the Activity row is current", () => {
  // Given
  window.location.hash = "#activity";

  // When
  render(<Shell>page</Shell>);

  // Then
  expect(currentRows()).toEqual(["nav-activity"]);
});

test("Given the shell on Metrics after Overview When the hash moves back to Overview Then only the Overview row is current", () => {
  // Given
  window.location.hash = "#overview";
  render(<Shell>page</Shell>);
  goTo("#metrics");

  // When
  goTo("#overview");

  // Then
  expect(currentRows()).toEqual(["nav-overview"]);
});

test("Given the Issues hash with a status When the shell renders Then only the Issues row is current", () => {
  // Given
  window.location.hash = "#issues/state=fail";

  // When
  render(<Shell>page</Shell>);

  // Then
  expect(currentRows()).toEqual(["nav-issues"]);
});

test("Given the Inbox hash When the shell renders Then only the Inbox row is current", () => {
  // Given
  window.location.hash = "#inbox";

  // When
  render(<Shell>page</Shell>);

  // Then
  expect(currentRows()).toEqual(["nav-inbox"]);
});

test("Given the shell on the Inbox When the hash moves to Work items Then the Inbox row is no longer current", () => {
  // Given
  window.location.hash = "#inbox";
  render(<Shell>page</Shell>);

  // When
  goTo("#work-items");

  // Then
  expect(currentRows()).toEqual(["nav-work-items"]);
});
