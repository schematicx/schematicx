import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { Shell } from "./Shell";

afterEach(cleanup);

test("Given the shell When it renders Then the sidebar has a Metrics row under Work items that links to #metrics", () => {
  // Given
  const shell = <Shell>page</Shell>;

  // When
  render(shell);

  // Then
  const rows = [...screen.getByTestId("sidebar").querySelectorAll("a")].map((row) => [row.dataset.testid, row.textContent, row.getAttribute("href")]);
  expect(rows).toEqual([
    ["nav-work-items", "Work items", "#work-items"],
    ["nav-metrics", "Metrics", "#metrics"],
  ]);
});

test("Given the shell without a page When it renders Then only the Work items row is current", () => {
  // Given
  const shell = <Shell>page</Shell>;

  // When
  render(shell);

  // Then
  expect(screen.getByTestId("nav-work-items").getAttribute("aria-current")).toBe("page");
  expect(screen.getByTestId("nav-metrics").getAttribute("aria-current")).toBeNull();
});

test("Given the shell on the Metrics page When it renders Then only the Metrics row is current", () => {
  // Given
  const shell = <Shell page="metrics">page</Shell>;

  // When
  render(shell);

  // Then
  expect(screen.getByTestId("nav-metrics").getAttribute("aria-current")).toBe("page");
  expect(screen.getByTestId("nav-work-items").getAttribute("aria-current")).toBeNull();
});
