import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import states from "../../pixel-diff/states/app.mjs";
import { StateIndex } from "./stateIndex";

afterEach(cleanup);

const linkOf = (name: string) => screen.getByRole("link", { name });

test("Given the pixel-diff states When the list is drawn Then each state links to its scene and route", () => {
  // Given every state of states/app.mjs
  const named = states.map((state) => state.name);

  // When the list is drawn
  render(<StateIndex />);

  // Then each state has a link, and overview-core's opens the overview scene at core's floor
  const linked = new Set(screen.getAllByRole("link").map((link) => link.textContent));
  expect(named.filter((name) => !linked.has(name))).toEqual([]);
  expect(linkOf("overview-core").getAttribute("href")).toBe("fixtures.html?scene=overview#overview/factory=core");
  expect(linkOf("overview-layout").getAttribute("href")).toBe("fixtures.html?scene=overview,layout#overview/factory=core/layout=shaped");
});

test("Given a state with no scene When the list is drawn Then its link has no scene query", () => {
  // Given the inbox state, which names no scene
  const inbox = states.find((state) => state.name === "inbox");

  // When the list is drawn
  render(<StateIndex />);

  // Then its link is the route alone
  expect(inbox?.scene).toBeUndefined();
  expect(linkOf("inbox").getAttribute("href")).toBe("fixtures.html#inbox");
});

test("Given a state reached by typing When the list is drawn Then its entry names the steps beyond the route", () => {
  // Given inbox-empty, reached by typing zzz into the search, and token, reached by its address alone
  // When the list is drawn
  render(<StateIndex />);

  // Then inbox-empty's entry says so and token's says nothing more
  const typed = linkOf("inbox-empty").closest("li")!;
  expect(within(typed).getByText(/type “zzz” into inboxSearch/)).toBeTruthy();
  expect(linkOf("token").closest("li")!.textContent).toBe("token");
});

test("Given the fixture scenes When the list is drawn Then each scene links to the page with it", () => {
  // Given the scenes the fixture world understands
  // When the list is drawn
  render(<StateIndex />);

  // Then the old world's scenes and go-floors each have a link
  expect(linkOf("agents").getAttribute("href")).toBe("fixtures.html?scene=agents");
  expect(linkOf("go-floors").getAttribute("href")).toBe("fixtures.html?scene=go-floors");
});
