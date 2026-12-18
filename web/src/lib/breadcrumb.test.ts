import { describe, expect, it } from "vitest";
import { breadcrumb, otherAgentCrumb, type CrumbActions } from "./breadcrumb";

const workItem = { ref: "C-37", number: 118, title: "Prorate seat changes" };
const core = { key: "core", name: "Features" };
const actions: CrumbActions = { building: () => undefined, back: () => undefined, workItem: () => undefined };

describe("breadcrumb", () => {
  it("Given a work item opened from the building When its breadcrumb is built Then it is Factory Overview, which goes back, › the work item", () => {
    // Given
    const input = { origin: "building" as const, floor: core, workItem, agent: null, actions };

    // When
    const crumbs = breadcrumb(input);

    // Then
    expect(crumbs).toEqual([
      { label: "Factory Overview", open: actions.back },
      { label: "C-37 Prorate seat changes", open: null },
    ]);
  });

  it("Given a work item without an issue opened from the building When its breadcrumb is built Then its crumb is its ref and title", () => {
    // Given
    const input = { origin: "building" as const, floor: core, workItem: { ref: "C-70", title: "Tidy the copy" }, agent: null, actions };

    // When
    const crumbs = breadcrumb(input);

    // Then
    expect(crumbs).toEqual([
      { label: "Factory Overview", open: actions.back },
      { label: "C-70 Tidy the copy", open: null },
    ]);
  });

  it("Given a work item opened from the Features floor When its breadcrumb is built Then Factory Overview opens the building and Features floor goes back", () => {
    // Given
    const input = { origin: "floor" as const, floor: core, workItem, agent: null, actions };

    // When
    const crumbs = breadcrumb(input);

    // Then
    expect(crumbs).toEqual([
      { label: "Factory Overview", open: actions.building },
      { label: "Features floor", open: actions.back },
      { label: "C-37 Prorate seat changes", open: null },
    ]);
  });

  it.each([
    ["issues", "Work items"],
    ["prs", "Pull requests"],
    ["activity", "Activity"],
  ] as const)("Given a work item opened from the %s page When its breadcrumb is built Then it starts at %s, which goes back", (origin, label) => {
    // Given
    const input = { origin, floor: core, workItem, agent: null, actions };

    // When
    const crumbs = breadcrumb(input);

    // Then
    expect(crumbs).toEqual([
      { label, open: actions.back },
      { label: "C-37 Prorate seat changes", open: null },
    ]);
  });

  it("Given a work item with no origin When its breadcrumb is built Then it starts at Work items", () => {
    // Given
    const input = { origin: null, floor: core, workItem, agent: null, actions };

    // When
    const crumbs = breadcrumb(input);

    // Then
    expect(crumbs).toEqual([
      { label: "Work items", open: actions.back },
      { label: "C-37 Prorate seat changes", open: null },
    ]);
  });

  it("Given a floor whose name is unknown When the breadcrumb of a work item opened from it is built Then the floor crumb reads its key", () => {
    // Given
    const input = { origin: "floor" as const, floor: { key: "core", name: null }, workItem, agent: null, actions };

    // When
    const crumbs = breadcrumb(input);

    // Then
    expect(crumbs[1]).toEqual({ label: "core floor", open: actions.back });
  });

  it("Given a work item from the floor with Review (1)'s page open When its breadcrumb is built Then the work item opens its overview and Review (1) ends the path", () => {
    // Given
    const input = { origin: "floor" as const, floor: core, workItem, agent: { label: "Review (1)" }, actions };

    // When
    const crumbs = breadcrumb(input);

    // Then
    expect(crumbs).toEqual([
      { label: "Factory Overview", open: actions.building },
      { label: "Features floor", open: actions.back },
      { label: "C-37 Prorate seat changes", open: actions.workItem },
      { label: "Review (1)", open: null },
    ]);
  });

  it("Given the page of the second Build agent When the breadcrumb is built Then the path ends at Build (2)", () => {
    // Given
    const input = { origin: null, floor: core, workItem, agent: { label: "Build (2)" }, actions };

    // When
    const crumbs = breadcrumb(input);

    // Then
    expect(crumbs[crumbs.length - 1]).toEqual({ label: "Build (2)", open: null });
  });

  it("Given the page of a station's only agent named Build When the breadcrumb is built Then the path ends at Build with no number", () => {
    // Given
    const input = { origin: null, floor: core, workItem, agent: { label: "Build" }, actions };

    // When
    const crumbs = breadcrumb(input);

    // Then
    expect(crumbs[crumbs.length - 1]).toEqual({ label: "Build", open: null });
  });
});

describe("otherAgentCrumb", () => {
  it("Given Review (2) as the other agent When its crumb is built Then it reads Review (2), opens it and is marked agent-other", () => {
    // Given
    const open = () => undefined;

    // When
    const crumb = otherAgentCrumb("Review (2)", open);

    // Then
    expect(crumb).toEqual({ label: "Review (2)", open, testId: "agent-other" });
  });
});
