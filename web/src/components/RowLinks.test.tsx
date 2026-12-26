import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { RowLinks } from "./RowLinks";

afterEach(cleanup);

const ISSUE_URL = "https://github.com/o/r/issues/57";
const ISSUE = [{ tracker: "github", key: "o/r#57", url: ISSUE_URL }];

const showRow = (onOpen = vi.fn()) => {
  render(
    <RowLinks links={ISSUE}>
      <button type="button" onClick={onOpen}>C-3 Prorate seats</button>
    </RowLinks>,
  );
  return onOpen;
};

// The elements Tab visits, in order: those focusable by default and not taken out with a negative tabindex.
const tabStops = () =>
  [...document.body.querySelectorAll<HTMLElement>("button, a[href], input, select, textarea, [tabindex]")].filter(
    (el) => el.tabIndex >= 0 && !el.hasAttribute("disabled"),
  );

describe("RowLinks", () => {
  it("Given a row with its GitHub issue When the row is clicked Then the work item opens", () => {
    // Given
    const onOpen = showRow();

    // When
    fireEvent.click(screen.getByRole("button", { name: "C-3 Prorate seats" }));

    // Then
    expect(onOpen).toHaveBeenCalledTimes(1);
  });

  it("Given a row with its GitHub issue When the issue link is clicked Then the work item does not open", () => {
    // Given
    const onOpen = showRow();

    // When
    fireEvent.click(screen.getByRole("link", { name: "#57" }));

    // Then
    expect(onOpen).not.toHaveBeenCalled();
  });

  it("Given a row with its GitHub issue When it renders Then the link opens the issue in a new tab", () => {
    // When
    showRow();

    // Then
    const link = screen.getByRole("link", { name: "#57" });
    expect([link.getAttribute("href"), link.getAttribute("target")]).toEqual([ISSUE_URL, "_blank"]);
  });

  it("Given a row with its GitHub issue When tabbing through the list Then the row and then its link are separate stops", () => {
    // When
    showRow();

    // Then
    expect(tabStops()).toEqual([screen.getByRole("button", { name: "C-3 Prorate seats" }), screen.getByRole("link", { name: "#57" })]);
  });

  it("Given a row without an issue When it renders Then it keeps the empty link column, so it ends where a row with an issue does", () => {
    // When
    const { container } = render(
      <RowLinks links={[]}>
        <button type="button">C-70 Tidy the copy</button>
      </RowLinks>,
    );

    // Then
    const row = container.firstElementChild!;
    expect([row.className, row.lastElementChild?.className, screen.queryByRole("link")]).toEqual(["row-item", "row-links", null]);
  });
});
