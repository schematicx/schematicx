import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { App } from "./App";
import { fakeApi } from "./fixtures/fakeApi";
import { WORK_ITEM_DETAILS } from "./fixtures/sample";
import { parseRoute, ROUTES } from "./router";

afterEach(() => {
  cleanup();
  window.location.hash = "";
});

// Opens `hash` against the fixtures' server, whose w-1 went Build, Review, then back to Build.
function renderFixtures(hash: string) {
  window.location.hash = hash;
  render(<App api={fakeApi(parseRoute(hash))} />);
}

test("Given the fixtures' w-1 with three visits When its page opens Then each Timeline row shows its own visit's times", async () => {
  // Given
  const hash = "#work-item/w-1";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(screen.getAllByTestId("tl-agent")).toHaveLength(3));
  const rows = screen.getAllByTestId("tl-agent").map((row) => row.textContent);
  expect(rows).toEqual(["10:00Build (1)20m 00s", "10:20Review10m 00s", "10:30Build (2)2m 10s · now"]);
});

test("Given a station with two agents When the chat address names the station alone Then the newest agent's chat opens", async () => {
  // Given
  const hash = "#work-item/w-1/agent=build";

  // When
  renderFixtures(hash);

  // Then
  expect((await screen.findByTestId("agent-title")).textContent).toBe("Build (2)");
  expect(screen.getByTestId("work-item-handoff")).toBeTruthy();
});

test("Given a station with two agents When the chat address names agent 1 Then its chat opens from the agent endpoint", async () => {
  // Given
  const hash = "#work-item/w-1/agent=build-1";

  // When
  renderFixtures(hash);

  // Then
  expect((await screen.findByTestId("agent-title")).textContent).toBe("Build (1)");
  expect(screen.getByTestId("work-item-output").textContent).toContain("Added a confirm dialog that names the project.");
  expect(screen.queryByTestId("work-item-handoff")).toBeNull();
});

test("Given a station with two agents When the chat address names an agent it never had Then the not-found page shows", async () => {
  // Given
  const hash = "#work-item/w-1/agent=build-9";

  // When
  renderFixtures(hash);

  // Then
  expect(await screen.findByTestId("work-item-not-found")).toBeTruthy();
});

test("Given the fixtures' w-1 with a PR When its page opens Then the source line links PR #<n> to the PR", async () => {
  // Given
  const hash = "#work-item/w-1";
  const pr = WORK_ITEM_DETAILS["w-1"]!.pr!;

  // When
  renderFixtures(hash);

  // Then
  const link = await screen.findByTestId("work-item-pr-link");
  expect(link.textContent).toBe(`PR #${pr.number}`);
  expect(link.getAttribute("href")).toBe(pr.url);
});

test("Given the fixtures' waiting w-15 When the person replies in its chat Then the fake server takes it and it shows as theirs", async () => {
  // Given
  renderFixtures("#work-item/w-15/agent=build");
  fireEvent.change(await screen.findByRole("textbox", { name: "Reply" }), { target: { value: "Yes, send a copy." } });

  // When
  fireEvent.click(screen.getByRole("button", { name: "Send" }));

  // Then
  await waitFor(() => expect(screen.getByTestId("work-item-entry-3").textContent).toBe("YouYes, send a copy."));
  expect(screen.queryByTestId("agent-reply-error")).toBeNull();
});

const timeline = () => screen.getByTestId("work-item-timeline");
const bannerTitle = () => screen.getByTestId("status-title").textContent;

test("Given the fixtures' spawns-queued scene When its page opens Then a spawn row points back at Build and says queued", async () => {
  // Given
  const hash = "#work-item/spawns-queued";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(timeline().querySelectorAll(".tl-row.spawn")).toHaveLength(2));
  const queued = timeline().querySelectorAll(".tl-row.spawn")[1]!;
  expect(queued.textContent).toContain("← Build");
  expect(queued.textContent).toContain("queued");
});

test("Given the fixtures' spawns-queued scene When its page opens Then the banner says Build is waiting on 2 agents", async () => {
  // Given
  const hash = "#work-item/spawns-queued";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(bannerTitle()).toBe("Build is waiting on 2 agents"));
});

test("Given the fixtures' spawns-running scene When its page opens Then both spawns run under Build and none is queued", async () => {
  // Given
  const hash = "#work-item/spawns-running";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(timeline().querySelectorAll(".tl-row.spawn")).toHaveLength(2));
  expect(timeline().querySelectorAll(".tl-row.spawn.wk-tl-running")).toHaveLength(2);
  expect(bannerTitle()).toBe("Build is waiting on 2 agents");
});

test("Given the fixtures' spawns-back scene with nothing left to wait on When its page opens Then Build runs and no spawn banner shows", async () => {
  // Given
  const hash = "#work-item/spawns-back";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(bannerTitle()).toBe("Build is running"));
  expect(timeline().querySelectorAll(".tl-row.spawn.wk-tl-done")).toHaveLength(2);
});

test("Given the fixtures' list with the scheduled flag When it loads Then the scheduled row shows no issue number", async () => {
  // Given
  const hash = "#work-items/scheduled";

  // When
  renderFixtures(hash);

  // Then
  const row = await screen.findByTestId("work-item-row-w-16");
  expect(row.textContent).not.toContain("#0");
});

test("Given the fixtures' scheduled w-16 When its page opens Then the header says Scheduled · sweep", async () => {
  // Given
  const hash = "#work-item/w-16";

  // When
  renderFixtures(hash);

  // Then
  expect((await screen.findByTestId("work-item-scheduled")).textContent).toBe("Scheduled · sweep");
  expect(screen.queryByTestId("work-item-issue-link")).toBeNull();
});

test("Given the fixtures' full factory When #overview/factory=full opens Then its map shows w-14 at Triage, +1 at Build and Implement's spawned agents, with Overview selected", async () => {
  // Given
  const hash = "#overview/factory=full";

  // When
  renderFixtures(hash);

  // Then
  await screen.findByTestId("fe-map");
  expect(screen.getByTestId("live-pill").textContent).toBe("Live · 4 open");
  expect(within(screen.getByTestId("station-triage")).getByTestId("chip-w-14")).toBeTruthy();
  expect(screen.getByTestId("chip-more-build").textContent).toBe("+1");
  expect(screen.getByTestId("station-implement").textContent).toContain("2 spawned");
  expect(screen.getByTestId("nav-overview").getAttribute("aria-current")).toBe("page");
});

test("Given the fixtures' minimal factory When its map opens Then it reads Live · 0 open with its one station drawn", async () => {
  // Given
  const hash = "#overview/factory=minimal";

  // When
  renderFixtures(hash);

  // Then
  expect((await screen.findByTestId("live-pill")).textContent).toBe("Live · 0 open");
  expect(screen.getByTestId("station-answer")).toBeTruthy();
});

test("Given an unknown factory key When its map opens on the fixtures Then it says No such factory", async () => {
  // Given
  const hash = "#overview/factory=nope";

  // When
  renderFixtures(hash);

  // Then
  expect((await screen.findByTestId("factory-not-found")).textContent).toContain("No such factory");
});

test("Given a work item address back to the full factory's map When it opens Then its breadcrumb starts with Full, linking to that map", async () => {
  // Given
  const hash = "#work-item/w-13/back=overview/factory=full";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(screen.getByTestId("crumb-factory").textContent).toBe("Full"));
  expect(screen.getByTestId("crumb-factory").getAttribute("href")).toBe("#overview/factory=full");
});

test("Given a plain work item address When it opens Then its breadcrumb starts with Work items", async () => {
  // Given
  const hash = "#work-item/w-13";

  // When
  renderFixtures(hash);

  // Then
  expect((await screen.findByTestId("crumb-work-items")).getAttribute("href")).toBe("#work-items");
  expect(screen.queryByTestId("crumb-factory")).toBeNull();
});

test("Given the fixtures' prs route When it opens Then the page lists the open PRs of every factory, newest first", async () => {
  // Given
  const hash = ROUTES.find((route) => route.name === "prs")!.hash;

  // When
  renderFixtures(hash);

  // Then
  expect(await listedPrs()).toEqual(["pr-row-w-12", "pr-row-w-9"]);
  expect(screen.getByTestId("pr-state-w-9").textContent).toBe("Waiting for you to merge");
});

async function listedPrs() {
  await screen.findByTestId("page-prs");
  return within(screen.getByTestId("pr-list")).queryAllByTestId(/^pr-row-/).map((row) => row.dataset.testid);
}

test.each(["#prs/state=bogus", "#prs/factory=nope"])("Given the hash %s When it opens Then it lists what #prs lists", async (hash) => {
  // Given the hash

  // When
  renderFixtures(hash);

  // Then
  expect(await listedPrs()).toEqual(["pr-row-w-12", "pr-row-w-9"]);
});

test("Given the Pull requests page When choosing the status Merged Then the hash names it and the merged PR is listed", async () => {
  // Given
  renderFixtures("#prs");
  fireEvent.click(await screen.findByTestId("prs-status"));

  // When
  fireEvent.click(await screen.findByTestId("prs-status-merged"));

  // Then
  await waitFor(() => expect(window.location.hash).toBe("#prs/state=merged"));
  await waitFor(async () => expect(await listedPrs()).toEqual(["pr-row-w-10"]));
});

test.each([
  ["choosing the factory Full", "prs-factory", "prs-factory-full", "#prs/factory=full"],
  ["choosing the sort Oldest", "prs-sort", "prs-sort-oldest", "#prs/sort=oldest"],
])("Given the Pull requests page When %s Then the hash names it", async (_, button, item, hash) => {
  // Given
  renderFixtures("#prs");
  fireEvent.click(await screen.findByTestId(button));

  // When
  fireEvent.click(await screen.findByTestId(item));

  // Then
  await waitFor(() => expect(window.location.hash).toBe(hash));
});

test("Given the Pull requests page When typing a search Then the hash holds it and only the matching PR is listed", async () => {
  // Given
  renderFixtures("#prs");

  // When
  fireEvent.change(await screen.findByTestId("prs-search"), { target: { value: "csv" } });

  // Then
  await waitFor(() => expect(window.location.hash).toBe("#prs/q=csv"));
  await waitFor(async () => expect(await listedPrs()).toEqual(["pr-row-w-9"]));
});

test("Given a hash with a factory and a search When it opens Then only that factory's matching PRs are listed", async () => {
  // Given
  const hash = "#prs/factory=full/q=%2358";

  // When
  renderFixtures(hash);

  // Then
  expect(await listedPrs()).toEqual(["pr-row-w-9"]);
  expect(screen.getByTestId("prs-factory").textContent).toBe("FactoryFull▾");
});

test.each([
  ["prs-all", () => expect(screen.getByTestId("pr-row-w-10")).toBeTruthy()],
  ["prs-factory", () => expect(screen.getByTestId("prs-factory").textContent).toBe("FactoryFull▾")],
  ["prs-search", () => expect(screen.getByTestId("prs-empty").textContent).toBe("No pull requests match “snap”")],
  ["prs-status-menu", () => expect(screen.getByTestId("prs-status-menu")).toBeTruthy()],
])("Given the fixtures' %s route When it opens Then it shows its filter", async (name, shows) => {
  // Given
  const hash = ROUTES.find((route) => route.name === name)!.hash;

  // When
  renderFixtures(hash);

  // Then
  await screen.findByTestId("page-prs");
  await waitFor(shows);
});

test("Given the fixtures' activity route When it opens Then it lists the events by day with Activity current", async () => {
  // Given
  const hash = ROUTES.find((route) => route.name === "activity")!.hash;

  // When
  renderFixtures(hash);

  // Then
  await screen.findByTestId("page-activity");
  const days = screen.getAllByTestId("activity-day").map((day) => day.textContent);
  expect(days.slice(0, 2)).toEqual(["Today2 events", "Yesterday2 events"]);
  expect(days).toHaveLength(4);
  expect(screen.getByTestId("nav-activity").getAttribute("aria-current")).toBe("page");
});

test("Given the fixtures' activity page When a row is clicked Then that work item's page opens", async () => {
  // Given
  renderFixtures("#activity");
  const row = (await screen.findAllByTestId("activity-row"))[0]!;

  // When
  fireEvent.click(row);

  // Then
  expect((await screen.findByTestId("work-item-title")).textContent).toContain("Snap guides between frames");
});

const listedActivity = () => screen.queryAllByTestId("activity-row").map((row) => row.querySelector(".ac-id")!.textContent);

test("Given the Activity page's Event menu When Failed is picked Then the hash holds it and only the failures are listed", async () => {
  // Given
  renderFixtures("#activity/event-menu");

  // When
  fireEvent.click(await screen.findByTestId("activity-event-fail"));

  // Then
  await waitFor(() => expect(window.location.hash).toBe("#activity/event=fail/event-menu"));
  await waitFor(() => expect(listedActivity()).toEqual(["w-11", "w-6"]));
});

test("Given the Activity page's Factory menu When Minimal is picked Then the hash holds it and only Minimal's events are listed", async () => {
  // Given
  renderFixtures("#activity/factory-menu");

  // When
  fireEvent.click(await screen.findByTestId("activity-factory-minimal"));

  // Then
  await waitFor(() => expect(window.location.hash).toBe("#activity/factory=minimal/factory-menu"));
  await waitFor(() => expect(listedActivity()).toEqual(["w-12", "w-12", "w-6"]));
});

test("Given the Activity page When typing a search Then the hash holds it and only the matching events are listed", async () => {
  // Given
  renderFixtures("#activity");

  // When
  fireEvent.change(await screen.findByTestId("activity-search"), { target: { value: "#57" } });

  // Then
  await waitFor(() => expect(window.location.hash).toBe("#activity/q=%2357"));
  await waitFor(() => expect(listedActivity()).toEqual(["w-11"]));
});

test("Given a hash with a factory, a kind and a search When it opens Then the page shows them applied", async () => {
  // Given
  const hash = "#activity/q=grid/factory=minimal/event=moved";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(listedActivity()).toEqual(["w-12"]));
  expect(screen.getByTestId("activity-factory").textContent).toBe("FactoryMinimal▾");
  expect(screen.getByTestId("activity-event").textContent).toBe("EventMoved on▾");
  expect((screen.getByTestId("activity-search") as HTMLInputElement).value).toBe("grid");
});

test.each([
  ["activity-period=7d", () => expect(screen.getAllByTestId(/^activity-bar-\d+$/)).toHaveLength(7)],
  ["activity-event", () => expect(screen.getByTestId("activity-event").textContent).toBe("EventFailed▾")],
  ["activity-factory", () => expect(screen.getByTestId("activity-factory").textContent).toBe("FactoryMinimal▾")],
  ["activity-search", () => expect(screen.getByTestId("activity-none").textContent).toBe("No events match “zzz”.")],
  ["activity-factory-menu", () => expect(screen.getByTestId("activity-factory-menu")).toBeTruthy()],
  ["activity-event-menu", () => expect(screen.getByTestId("activity-event-menu")).toBeTruthy()],
  ["activity-period-menu", () => expect(screen.getByTestId("activity-period-menu")).toBeTruthy()],
])("Given the fixtures' %s route When it opens Then it shows its filter", async (name, shows) => {
  // Given
  const hash = ROUTES.find((route) => route.name === name)!.hash;

  // When
  renderFixtures(hash);

  // Then
  await screen.findByTestId("page-activity");
  await waitFor(shows);
});
