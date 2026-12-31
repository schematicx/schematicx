import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import states from "../../pixel-diff/states/app.mjs";
import { StateIndex } from "./stateIndex";

afterEach(cleanup);

const linkOf = (name: string) => screen.getByRole("link", { name });

test("Given the pixel-diff states When the list is drawn Then each state has a link", () => {
  // Given every state of states/app.mjs
  const named = states.map((state) => state.name);

  // When the list is drawn
  render(<StateIndex />);

  // Then each state has a link
  const linked = new Set(screen.getAllByRole("link").map((link) => link.textContent));
  expect(named.filter((name) => !linked.has(name))).toEqual([]);
});

test("Given the pixel-diff states When the list is drawn Then each state's link asks for its own scenes in the old world", () => {
  // Given every state of states/app.mjs, with the scenes it names
  const wanted = states.map((state) => ({ name: state.name, scene: state.scene?.join(",") ?? null, world: "old" }));

  // When the list is drawn
  render(<StateIndex />);

  // Then each state's link has the same scenes and the old world in its query
  const links = within(screen.getByRole("list", { name: "States" })).getAllByRole("link");
  const linked = links.map((link) => {
    const query = new URLSearchParams(link.getAttribute("href")!.split("#")[0]);
    return { name: link.textContent, scene: query.get("scene"), world: query.get("world") };
  });
  expect(linked).toEqual(wanted);
});

test("Given a state reached by a goto When the list is drawn Then its link opens the goto's page in the old world", () => {
  // Given ticket-118, reached by going to #work-item/118, which its descriptive route #ticket/118 is not
  // When the list is drawn
  render(<StateIndex />);

  // Then its link opens #work-item/118 in the old world, as the checks open it
  expect(linkOf("ticket-118").getAttribute("href")).toBe("?world=old#work-item/118");
});

test("Given a state reached by clicks When the list is drawn Then its link opens its scenes in the old world with no route", () => {
  // Given edit-minimal, reached from the start page by opening the Minimal floor and its editor
  // When the list is drawn
  render(<StateIndex />);

  // Then its link opens the start page in the old world, and its entry lists every click from there
  const entry = linkOf("edit-minimal").closest("li")!;
  expect(linkOf("edit-minimal").getAttribute("href")).toBe("?world=old");
  expect(entry.textContent).toBe("edit-minimal then click overviewButton, click floor minimal, click editFloor, click stationCard review");
});

test("Given a state with scenes When the list is drawn Then its link names the scenes and the old world", () => {
  // Given overview-layout, which needs the overview and layout scenes
  // When the list is drawn
  render(<StateIndex />);

  // Then its link asks for both scenes and the old world
  expect(linkOf("overview-layout").getAttribute("href")).toBe("?scene=overview,layout&world=old");
});

test("Given clicks before a goto When the list is drawn Then the entry lists only the steps after the goto", () => {
  // Given metrics-hover, which clicks to Metrics and then goes to #metrics/hover=2002
  // When the list is drawn
  render(<StateIndex />);

  // Then its link opens #metrics/hover=2002 and its entry names no click
  expect(linkOf("metrics-hover").getAttribute("href")).toBe("?world=old#metrics/hover=2002");
  expect(linkOf("metrics-hover").closest("li")!.textContent).toBe("metrics-hover");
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

test("Given the fixture scenes When the list is drawn Then each scene links to a page it changes", () => {
  // Given the layout scene, which shapes core's floor, and go-floors, which keeps Go's sample floors
  // When the list is drawn
  render(<StateIndex />);

  // Then each opens in the old world at the floor it changes
  expect(linkOf("layout").getAttribute("href")).toBe("?scene=layout&world=old#overview/factory=core");
  expect(linkOf("go-floors").getAttribute("href")).toBe("?scene=go-floors&world=old#overview/factory=full");
});
