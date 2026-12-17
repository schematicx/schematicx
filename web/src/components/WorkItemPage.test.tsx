import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { WORK_ITEM_DETAILS } from "../fixtures/sample";
import { WorkItemPage } from "./WorkItemPage";

afterEach(cleanup);

test("Given a work item whose banner has a link When its page is shown Then the banner opens that link in a new tab", () => {
  // Given
  const base = WORK_ITEM_DETAILS["w-6"]!;
  const url = "https://github.com/acme/layout-studio/pull/12";
  const item = { ...base, banner: { title: "Waiting for you to merge PR #12", body: "", link: { text: "Open PR #12", url } } };

  // When
  render(<WorkItemPage item={item} />);

  // Then
  const link = screen.getByTestId("status-link");
  expect([link.textContent, link.getAttribute("href"), link.getAttribute("target")]).toEqual(["Open PR #12", url, "_blank"]);
});

function withCurrentProvider(provider: "claude" | "codex") {
  const base = WORK_ITEM_DETAILS["w-13"]!;
  return { ...base, agents: base.agents.map((agent) => ({ ...agent, provider })) };
}

test("Given a work item whose current agent runs on codex When its page is shown Then the header says Codex", () => {
  // Given
  const item = withCurrentProvider("codex");

  // When
  render(<WorkItemPage item={item} />);

  // Then
  expect(screen.getByTestId("work-item-provider").textContent).toBe("Codex");
});

test("Given a work item whose current agent runs on claude When its page is shown Then the header names no provider", () => {
  // Given
  const item = withCurrentProvider("claude");

  // When
  render(<WorkItemPage item={item} />);

  // Then
  expect(screen.getByTestId("work-item-source").textContent).not.toContain("Codex");
});

test("Given a work item opened from the Full factory's map When its page is shown Then the breadcrumb starts with Full, leading to its map", () => {
  // Given
  const item = WORK_ITEM_DETAILS["w-13"]!;

  // When
  render(<WorkItemPage item={item} back={{ key: "full", name: "Full" }} />);

  // Then
  const crumb = screen.getByTestId("crumb-factory");
  expect([crumb.textContent, crumb.getAttribute("href")]).toEqual(["Full", "#overview/factory=full"]);
  expect(screen.queryByTestId("crumb-work-items")).toBeNull();
});

test("Given a work item opened without a way back When its page is shown Then the breadcrumb starts with Work items", () => {
  // Given
  const item = WORK_ITEM_DETAILS["w-13"]!;

  // When
  render(<WorkItemPage item={item} />);

  // Then
  expect(screen.getByTestId("crumb-work-items").getAttribute("href")).toBe("#work-items");
  expect(screen.queryByTestId("crumb-factory")).toBeNull();
});
