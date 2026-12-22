import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { readStyles } from "../test/readStyles";
import { Breadcrumb } from "./Breadcrumb";

const css = readStyles();

// The first rule whose selector list is exactly `selector`; jsdom does not load styles.css, so the test adds it.
function rule(selector: string): string {
  const start = css.indexOf(`${selector} {`);
  if (start < 0) throw new Error(`no rule for ${selector}`);
  return css.slice(start, css.indexOf("\n}", start) + 2);
}

afterEach(() => {
  cleanup();
  document.head.querySelectorAll("style[data-breadcrumb-test]").forEach((style) => style.remove());
});

const noop = () => undefined;

const floorPath = [
  { label: "Factory Overview", open: noop },
  { label: "Features floor", open: noop },
  { label: "#118 Prorate seat changes", open: null },
];

describe("Breadcrumb", () => {
  it("Given a ticket's path from its floor When the breadcrumb shows Then it reads the crumbs joined by › with no back chevron or Esc hint", () => {
    // Given
    const crumbs = floorPath;

    // When
    render(<Breadcrumb crumbs={crumbs} />);

    // Then
    expect(screen.getByTestId("breadcrumb").textContent).toBe("Factory Overview›Features floor›#118 Prorate seat changes");
    expect(screen.getByTestId("breadcrumb").querySelector("kbd")).toBeNull();
  });

  it("Given a ticket's path When the breadcrumb shows Then only the last crumb is the current page and is no button", () => {
    // Given
    const crumbs = floorPath;

    // When
    render(<Breadcrumb crumbs={crumbs} />);

    // Then
    expect(screen.getByTestId("crumb-0").tagName).toBe("BUTTON");
    expect(screen.getByTestId("crumb-1").tagName).toBe("BUTTON");
    expect(screen.getByTestId("crumb-2").tagName).not.toBe("BUTTON");
    expect(screen.getByTestId("crumb-2").getAttribute("aria-current")).toBe("page");
    expect(screen.getByTestId("crumb-0").getAttribute("aria-current")).toBeNull();
  });

  it("Given a ticket's path When the floor crumb is clicked Then the floor crumb is opened", () => {
    // Given
    let opened = "";
    const crumbs = [
      { label: "Factory Overview", open: () => (opened = "building") },
      { label: "Features floor", open: () => (opened = "floor") },
      { label: "#118 Prorate seat changes", open: null },
    ];
    render(<Breadcrumb crumbs={crumbs} />);

    // When
    fireEvent.click(screen.getByTestId("crumb-1"));

    // Then
    expect(opened).toBe("floor");
  });

  it("Given crumbs naming their own test ids When the breadcrumb shows Then each crumb carries its id instead of its index", () => {
    // Given
    const crumbs = [
      { label: "Factory Overview", open: noop, testId: "crumb-overview" },
      { label: "Features floor", open: null, testId: "crumb-floor" },
    ];

    // When
    render(<Breadcrumb crumbs={crumbs} />);

    // Then
    expect(screen.getByTestId("crumb-overview").textContent).toBe("Factory Overview");
    expect(screen.getByTestId("crumb-floor").textContent).toBe("Features floor");
    expect(screen.queryByTestId("crumb-0")).toBeNull();
  });

  it("Given a link to another agent When it is clicked Then that agent is opened from the bar's end, after the path", () => {
    // Given
    let opened = "";
    const path = [
      { label: "Work items", open: noop },
      { label: "#57 Crash", open: noop },
      { label: "Review (1)", open: null },
    ];
    render(<Breadcrumb crumbs={path} aside={{ label: "Review (2)", open: () => (opened = "review-2"), testId: "agent-other" }} />);

    // When
    fireEvent.click(screen.getByTestId("agent-other"));

    // Then
    expect(opened).toBe("review-2");
    expect(screen.getByTestId("breadcrumb").textContent).toBe("Work items›#57 Crash›Review (1)Review (2) ›");
  });

  it("Given no link to another agent When the breadcrumb shows Then the bar holds only the path", () => {
    // When
    render(<Breadcrumb crumbs={floorPath} aside={null} />);

    // Then
    expect(screen.queryByTestId("agent-other")).toBeNull();
  });

  it("Given a title holding control characters When the breadcrumb shows Then the title is drawn without them", () => {
    // Given
    const crumbs = [
      { label: "Work items", open: noop },
      { label: "#7 Fix\u0000 the‮ build", open: null },
    ];

    // When
    render(<Breadcrumb crumbs={crumbs} />);

    // Then
    expect(screen.getByTestId("crumb-1").textContent).toBe("#7 Fix the build");
  });

  it("Given a title far longer than the bar When the breadcrumb shows Then the title is on one line ending in an ellipsis", () => {
    // Given
    const style = document.createElement("style");
    style.dataset['breadcrumbTest'] = "";
    style.textContent = `${rule(".crumb-bar .crumb")}\n${rule(".crumb-bar .crumb.cur")}`;
    document.head.append(style);
    const title = "Prorate seat changes mid-cycle ".repeat(20).trim();

    // When
    render(<Breadcrumb crumbs={[{ label: "Work items", open: noop }, { label: `#118 ${title}`, open: null }]} />);

    // Then
    const shown = screen.getByTestId("crumb-1");
    expect(shown.textContent).toBe(`#118 ${title}`);
    expect(getComputedStyle(shown).getPropertyValue("text-overflow")).toBe("ellipsis");
    expect(getComputedStyle(shown).getPropertyValue("white-space")).toBe("nowrap");
  });
});
