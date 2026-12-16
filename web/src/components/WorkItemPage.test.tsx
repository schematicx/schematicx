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
