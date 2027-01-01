import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { App } from "./App";
import { fakeApi, goSampleApi } from "./fixtures/fakeApi";
import { WORK_ITEM_DETAILS } from "./fixtures/sample";
import { parseRoute, ROUTES } from "./router";

afterEach(() => {
  cleanup();
  window.location.hash = "";
});

// Opens `hash` against the Go sample's server, on #issues too, whose w-1 went Build, Review, then back to Build.
function renderFixtures(hash: string) {
  window.location.hash = hash;
  render(<App api={goSampleApi(parseRoute(hash))} />);
}

test("Given the fixtures' w-1 with three visits When its page opens Then each Timeline row shows its own agent and duration", async () => {
  // Given
  const hash = "#work-item/w-1";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(screen.getAllByTestId(/^tl-agent-/)).toHaveLength(3));
  const rows = screen.getAllByTestId(/^tl-agent-/).map((row) => [row.querySelector(".tl-name")!.textContent, row.querySelector(".tl-dur")!.textContent]);
  expect(rows.slice(0, 2)).toEqual([
    ["Build (1)", "20m"],
    ["Review", "10m"],
  ]);
  expect(rows[2]![0]).toBe("Build (2)");
  expect(rows[2]![1]).toMatch(/ · now$/);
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

test("Given the fixtures' w-1 with a PR When its page opens Then the Pull requests section links PR #<n> to the PR", async () => {
  // Given
  const hash = "#work-item/w-1";
  const pr = WORK_ITEM_DETAILS["w-1"]!.pr!;

  // When
  renderFixtures(hash);

  // Then
  const link = within(await screen.findByRole("region", { name: "Pull requests" })).getByRole("link");
  expect(link.textContent).toContain(`#${pr.number}`);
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

const timeline = () => screen.getByRole("region", { name: "Timeline" });
const bannerTitle = () => document.querySelector(".banner-title")?.textContent;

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
  expect(timeline().querySelectorAll(".tl-row.spawn .tl-icon.run")).toHaveLength(2);
  expect(bannerTitle()).toBe("Build is waiting on 2 agents");
});

test("Given the fixtures' spawns-back scene with nothing left to wait on When its page opens Then Build runs and no spawn banner shows", async () => {
  // Given
  const hash = "#work-item/spawns-back";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(bannerTitle()).toBe("Build is running"));
  expect(timeline().querySelectorAll(".tl-row.spawn.done")).toHaveLength(2);
});

test("Given the fixtures' list with the scheduled flag When it loads Then the scheduled row shows no issue number", async () => {
  // Given
  const hash = "#work-items/scheduled";

  // When
  renderFixtures(hash);

  // Then
  const row = (await screen.findAllByTestId(/^issue-row-.+-w-16$/))[0]!;
  expect(row.textContent).not.toContain("#0");
});

test("Given the fixtures' scheduled w-16 When its page opens Then the header says started by Sweep and links no issue", async () => {
  // Given
  const hash = "#work-item/w-16";

  // When
  renderFixtures(hash);

  // Then
  const header = (await screen.findByTestId("page-ticket")).querySelector(".ticket-header")!;
  expect(header.querySelector(".ticket-started-by")?.textContent).toBe("started by Sweep");
  expect(header.querySelector("a")).toBeNull();
});

test("Given the fixtures' w-17 without a repo When its page opens Then the source line says no repo is chosen and nothing links to GitHub", async () => {
  // Given
  const hash = "#work-item/w-17";

  // When
  renderFixtures(hash);

  // Then
  const source = await screen.findByTestId("ticket-source");
  expect(source.textContent).toContain("No repo chosen yet");
  expect(source.textContent).not.toContain("#");
  expect(screen.getByTestId("page-ticket").querySelector('a[href^="https://github.com"]')).toBeNull();
});

test("Given the fixtures' full factory When #overview/factory=full opens Then its map shows w-14 at Triage and +1 at Build, with no nav row selected", async () => {
  // Given
  const hash = "#overview/factory=full";

  // When
  renderFixtures(hash);

  // Then
  await screen.findByTestId("fe-map");
  expect(screen.getByTestId("live-pill").textContent).toBe("Live · 4 open");
  expect(within(screen.getByTestId("station-triage")).getByTestId("chip-w-14")).toBeTruthy();
  expect(screen.getByTestId("chip-more-build").textContent).toBe("+1");
  expect(screen.getByTestId("nav-overview").getAttribute("aria-current")).toBe("false");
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

test("Given a work item address back to the full factory's map When it opens Then its breadcrumb goes through Full floor, leading to that map", async () => {
  // Given
  const hash = "#work-item/w-13/back=overview/factory=full";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(screen.getByTestId("crumb-factory").textContent).toBe("Full floor"));
  expect(screen.getByTestId("crumb-overview").textContent).toBe("Factory Overview");
  fireEvent.click(screen.getByTestId("crumb-factory"));
  expect(window.location.hash).toBe("#overview/factory=full");
});

test("Given a plain work item address When it opens Then its breadcrumb starts with Work items", async () => {
  // Given
  const hash = "#work-item/w-13";

  // When
  renderFixtures(hash);

  // Then
  const first = await screen.findByTestId("crumb-work-items");
  expect(screen.queryByTestId("crumb-factory")).toBeNull();
  fireEvent.click(first);
  expect(window.location.hash).toBe("#work-items");
});

// Moves the address as the browser does on Back or a link: the hash changes, then hashchange fires.
function goTo(hash: string) {
  act(() => {
    window.location.hash = hash;
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
}

// Rows are `issue-row-<floor>-<id>`; the fixtures' floor keys have no dash, so the id is what follows the first one.
const issueRowIds = () => screen.queryAllByTestId(/^issue-row-/).map((row) => row.dataset['testid']!.slice("issue-row-".length).replace(/^[^-]+-/, ""));

test("Given the fixtures When #issues opens Then every work item is listed and the Status counts sum as the fixtures dictate", async () => {
  // Given
  const hash = "#issues";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(issueRowIds()).toEqual(["w-7", "w-11", "w-13", "w-14", "w-15", "w-8", "w-9", "w-10", "w-12"]));
  fireEvent.click(screen.getByTestId("issues-status"));
  await screen.findByTestId("issues-status-menu");
  const counts = ["all", "need", "fail", "run", "done"].map((key) => screen.getByTestId(`issues-status-count-${key}`).textContent);
  expect(counts).toEqual(["9", "1", "2", "2", "4"]);
});

test("Given the fixtures When #issues/state=fail opens Then only the failed work items are listed", async () => {
  // Given
  const hash = "#issues/state=fail";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(issueRowIds()).toEqual(["w-7", "w-11"]));
});

test("Given Failed chosen on #issues When the address goes Back Then #issues lists every work item again", async () => {
  // Given
  renderFixtures("#issues");
  await waitFor(() => expect(issueRowIds()).toHaveLength(9));
  fireEvent.click(screen.getByTestId("issues-status"));
  fireEvent.click(await screen.findByTestId("issues-status-fail"));
  expect(window.location.hash).toBe("#issues/state=fail");
  await waitFor(() => expect(issueRowIds()).toEqual(["w-7", "w-11"]));

  // When
  goTo("#issues");

  // Then
  await waitFor(() => expect(issueRowIds()).toHaveLength(9));
  expect(screen.getByTestId("issues-status").textContent).toBe("Status All 9▾");
});

test("Given an unknown state When #issues/state=bogus opens Then All is shown with every work item", async () => {
  // Given
  const hash = "#issues/state=bogus";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(issueRowIds()).toHaveLength(9));
  expect(screen.getByTestId("issues-status").textContent).toBe("Status All 9▾");
});

test("Given the fixtures When #issues/floor=minimal opens Then only minimal's work items are listed and counted", async () => {
  // Given
  const hash = "#issues/floor=minimal";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(issueRowIds()).toEqual(["w-15", "w-9", "w-12"]));
  fireEvent.click(screen.getByTestId("issues-status"));
  await screen.findByTestId("issues-status-menu");
  const counts = ["all", "need", "fail", "run", "done"].map((key) => screen.getByTestId(`issues-status-count-${key}`).textContent);
  expect(counts).toEqual(["3", "1", "0", "0", "2"]);
});

test("Given the fixtures When the Factory menu opens on #issues/state=done Then each factory's done count adds up to All's", async () => {
  // Given
  renderFixtures("#issues/state=done");
  await waitFor(() => expect(issueRowIds()).toHaveLength(4));

  // When
  fireEvent.click(screen.getByTestId("issues-floor"));

  // Then
  await screen.findByTestId("issues-floor-menu");
  const counts = ["all", "full", "minimal"].map((key) => screen.getByTestId(`issues-floor-count-${key}`).textContent);
  expect(counts).toEqual(["4", "2", "2"]);
});

test("Given an unknown factory When #issues/floor=nope opens Then every factory's work items are listed with Factory All", async () => {
  // Given
  const hash = "#issues/floor=nope";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(issueRowIds()).toHaveLength(9));
  expect(screen.getByTestId("issues-floor").textContent).toBe("Floor All▾");
});

test("Given Minimal chosen on #issues When the address goes Back Then #issues lists every work item again", async () => {
  // Given
  renderFixtures("#issues");
  await waitFor(() => expect(issueRowIds()).toHaveLength(9));
  fireEvent.click(screen.getByTestId("issues-floor"));
  fireEvent.click(await screen.findByTestId("issues-floor-minimal"));
  expect(window.location.hash).toBe("#issues/floor=minimal");
  await waitFor(() => expect(issueRowIds()).toHaveLength(3));

  // When
  goTo("#issues");

  // Then
  await waitFor(() => expect(issueRowIds()).toHaveLength(9));
  expect(screen.getByTestId("issues-floor").textContent).toBe("Floor All▾");
});

test("Given the fixtures When station Build is chosen Then only Build's work items are listed, the hash names it and reloading it shows the same", async () => {
  // Given
  renderFixtures("#issues");
  await waitFor(() => expect(issueRowIds()).toHaveLength(9));
  fireEvent.click(screen.getByTestId("issues-station"));

  // When
  fireEvent.click(await screen.findByTestId("issues-station-Build"));

  // Then
  const atBuild = ["w-7", "w-11", "w-13", "w-15", "w-9"];
  await waitFor(() => expect(issueRowIds()).toEqual(atBuild));
  expect(window.location.hash).toBe("#issues/station=Build");
  cleanup();
  renderFixtures("#issues/station=Build");
  await waitFor(() => expect(issueRowIds()).toEqual(atBuild));
});

test("Given the fixtures When #issues/floor=full/station=Build opens Then every Status, Factory and Station count matches a hand count", async () => {
  // Given
  const hash = "#issues/floor=full/station=Build";
  const countsOf = async (picker: string, keys: string[]) => {
    fireEvent.click(screen.getByTestId(picker));
    await screen.findByTestId(`${picker}-menu`);
    return keys.map((key) => screen.getByTestId(`${picker}-count-${key}`).textContent);
  };

  // When
  renderFixtures(hash);
  await waitFor(() => expect(issueRowIds()).toEqual(["w-7", "w-11", "w-13"]));
  const status = await countsOf("issues-status", ["all", "need", "fail", "run", "done"]);
  const factory = await countsOf("issues-floor", ["all", "full", "minimal"]);
  const station = await countsOf("issues-station", ["all", "Build", "Docs", "Triage"]);

  // Then
  expect({ status, factory, station }).toEqual({
    status: ["3", "0", "2", "1", "0"],
    factory: ["5", "3", "2"],
    station: ["6", "3", "1", "2"],
  });
});

test("Given an unknown station When #issues/station=nowhere opens Then every work item is listed with Station All", async () => {
  // Given
  const hash = "#issues/station=nowhere";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(issueRowIds()).toHaveLength(9));
  expect(screen.getByTestId("issues-station").textContent).toBe("Station All▾");
});

test("Given Full's station Merge with no work items at it When a link to #issues/station=Merge opens Then Merge stays chosen with nothing listed", async () => {
  // Given
  const hash = "#issues/station=Merge";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(screen.getByTestId("issues-empty").textContent).toBe("No work items matchin any status at Merge"));
  expect(screen.getByTestId("issues-station").textContent).toBe("Station Merge▾");
  expect(window.location.hash).toBe(hash);
});

test("Given the Station menu open on #issues When Full's empty agent station Merge is chosen Then the hash names it and nothing is listed", async () => {
  // Given
  renderFixtures("#issues/station-menu");
  const merge = await screen.findByTestId("issues-station-Merge");
  expect(screen.getByTestId("issues-station-count-Merge").textContent).toBe("0");

  // When
  fireEvent.click(merge);

  // Then
  await waitFor(() => expect(window.location.hash).toBe("#issues/station=Merge"));
  await waitFor(() => expect(screen.getByTestId("issues-station").textContent).toBe("Station Merge▾"));
  expect(issueRowIds()).toEqual([]);
});

test("Given Full's wait station Approval with no work items at it When the Station menu opens on #issues Then Approval is not listed", async () => {
  // Given
  const hash = "#issues/station-menu";

  // When
  renderFixtures(hash);

  // Then
  await screen.findByTestId("issues-station-Merge");
  expect(screen.queryByTestId("issues-station-Approval")).toBeNull();
});

test("Given #issues/station=Merge left for the Work items page When the address goes Back Then Merge is still chosen", async () => {
  // Given
  renderFixtures("#issues/station=Merge");
  await screen.findByTestId("issues-empty");
  goTo("#work-items");
  await waitFor(() => expect(screen.getByTestId("issues-station").textContent).toBe("Station All▾"));

  // When
  goTo("#issues/station=Merge");

  // Then
  await waitFor(() => expect(screen.getByTestId("issues-station").textContent).toBe("Station Merge▾"));
  expect(issueRowIds()).toEqual([]);
});

test("Given the fixtures When Failed at Docs opens Then it says no work items match, naming the status and the station", async () => {
  // Given
  const hash = "#issues/state=fail/station=Docs";

  // When
  renderFixtures(hash);

  // Then
  expect((await screen.findByTestId("issues-empty")).textContent).toBe("No work items matchin Failed at Docs");
});

test("Given the fixtures with no work items When #issues/empty opens Then it says there are no work items yet, as Go did", async () => {
  // Given
  const hash = "#issues/empty";

  // When
  renderFixtures(hash);

  // Then
  expect((await screen.findByTestId("work-items-empty")).textContent).toContain("No work items yet");
});

const issueCounts = async () => {
  fireEvent.click(screen.getByTestId("issues-status"));
  await screen.findByTestId("issues-status-menu");
  return ["all", "need", "fail", "run", "done"].map((key) => screen.getByTestId(`issues-status-count-${key}`).textContent);
};

test("Given the fixtures When #issues/q=%23142 opens Then only issue 142 is listed and the counts are those of #issues", async () => {
  // Given
  const hash = "#issues/q=%23142";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(issueRowIds()).toEqual(["w-13"]));
  expect(await issueCounts()).toEqual(["9", "1", "2", "2", "4"]);
});

test.each([
  ["#issues/state=done", ["w-12", "w-10", "w-9", "w-8"]],
  ["#issues/state=done/sort=number", ["w-12", "w-10", "w-8", "w-9"]],
  ["#issues/state=done/sort=nonsense", ["w-12", "w-10", "w-9", "w-8"]],
])("Given the fixtures When %s opens Then the done items are listed in that order", async (hash, ids) => {
  // Given the hash

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(issueRowIds()).toEqual(ids));
});

test("Given #issues When three characters are typed in the search Then the page still has one history entry", async () => {
  // Given
  renderFixtures("#issues");
  const field = await screen.findByTestId("issues-search");
  const entries = window.history.length;

  // When
  for (const text of ["s", "sn", "sna"]) fireEvent.change(field, { target: { value: text } });

  // Then
  expect([window.location.hash, window.history.length]).toEqual(["#issues/q=sna", entries]);
});

test("Given the fixtures When a search matches nothing Then it says no work items match the search", async () => {
  // Given
  const hash = "#issues/q=zebra";

  // When
  renderFixtures(hash);

  // Then
  expect((await screen.findByTestId("issues-empty")).textContent).toBe("No work items match “zebra”in any status");
});

test("Given the Issues list When a row is clicked Then the address lands on that work item, back to the Issues list", async () => {
  // Given
  renderFixtures("#issues");
  const row = await screen.findByTestId("issue-row-full-w-11");

  // When
  fireEvent.click(row);

  // Then
  expect(window.location.hash).toBe("#work-item/w-11/back=issues");
});

test("Given the fixtures' prs route When it opens Then the page lists the open PRs of every floor, newest first", async () => {
  // Given
  const hash = ROUTES.find((route) => route.name === "prs")!.hash;

  // When
  renderFixtures(hash);

  // Then
  expect(await listedPrs()).toEqual(["pr-row-139", "pr-row-58"]);
  expect(within(screen.getByTestId("pr-row-58")).getByText(/^Work item w-9 · /).textContent).toMatch(/^Work item w-9 · Approved · waiting for you to merge · \S+$/);
});

async function listedPrs() {
  await screen.findByTestId("page-prs");
  return within(screen.getByTestId("pr-list")).queryAllByTestId(/^pr-row-/).map((row) => row.dataset['testid']);
}

test.each(["#prs/state=bogus", "#prs/floor=nope"])("Given the hash %s When it opens Then it lists what #prs lists", async (hash) => {
  // Given the hash

  // When
  renderFixtures(hash);

  // Then
  expect(await listedPrs()).toEqual(["pr-row-139", "pr-row-58"]);
});

test("Given the Pull requests page When choosing the status Merged Then the hash names it and the merged PR is listed", async () => {
  // Given
  renderFixtures("#prs");
  fireEvent.click(await screen.findByTestId("prs-status"));

  // When
  fireEvent.click(await screen.findByTestId("prs-status-merged"));

  // Then
  await waitFor(() => expect(window.location.hash).toBe("#prs/state=merged"));
  await waitFor(async () => expect(await listedPrs()).toEqual(["pr-row-133"]));
});

test.each([
  ["choosing the floor Full", "prs-floor", "prs-floor-full", "#prs/floor=full"],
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
  fireEvent.change(await screen.findByTestId("prs-search"), { target: { value: "#58" } });

  // Then
  await waitFor(() => expect(window.location.hash).toBe("#prs/q=%2358"));
  await waitFor(async () => expect(await listedPrs()).toEqual(["pr-row-58"]));
});

test("Given a hash with a floor and a search When it opens Then only that floor's matching PRs are listed", async () => {
  // Given
  const hash = "#prs/floor=minimal/q=%2358";

  // When
  renderFixtures(hash);

  // Then
  expect(await listedPrs()).toEqual(["pr-row-58"]);
  expect(screen.getByTestId("prs-floor").textContent).toBe("Floor Minimal▾");
});

test.each([
  ["prs-all", () => expect(screen.getByTestId("pr-row-133")).toBeTruthy()],
  ["prs-floor", () => expect(screen.getByTestId("prs-floor").textContent).toBe("Floor Minimal▾")],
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
  const days = (await screen.findAllByTestId("activity-day")).map((day) => day.textContent);
  expect(days.slice(0, 2)).toEqual(["Today2 events", "Yesterday2 events"]);
  expect(days).toHaveLength(4);
  expect(screen.getByTestId("nav-activity").getAttribute("aria-current")).toBe("true");
});

test("Given the fixtures' activity page When a row is clicked Then that work item's page opens", async () => {
  // Given
  renderFixtures("#activity");
  const row = (await screen.findAllByTestId("activity-row"))[0]!;

  // When
  fireEvent.click(row);

  // Then
  expect((await screen.findByTestId("page-ticket")).querySelector(".ticket-head-title")?.textContent).toContain("Snap guides between frames");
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

test("Given the Activity page's Floor menu When Minimal is picked Then the hash holds it and only Minimal's events are listed", async () => {
  // Given
  renderFixtures("#activity/floor-menu");

  // When
  fireEvent.click(await screen.findByTestId("activity-floor-minimal"));

  // Then
  await waitFor(() => expect(window.location.hash).toBe("#activity/floor=minimal/floor-menu"));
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

test("Given a hash with a floor, a kind and a search When it opens Then the page shows them applied", async () => {
  // Given
  const hash = "#activity/q=grid/floor=minimal/event=moved";

  // When
  renderFixtures(hash);

  // Then
  await waitFor(() => expect(listedActivity()).toEqual(["w-12"]));
  expect(screen.getByTestId("activity-floor").textContent).toBe("Floor Minimal▾");
  expect(screen.getByTestId("activity-event").textContent).toBe("Event Moved on▾");
  expect(screen.getByTestId<HTMLInputElement>("activity-search").value).toBe("grid");
});

test.each([
  ["activity-period=7d", () => expect(screen.getAllByTestId(/^activity-bar-\d+$/)).toHaveLength(7)],
  ["activity-event", () => expect(screen.getByTestId("activity-event").textContent).toBe("Event Failed▾")],
  ["activity-floor", () => expect(screen.getByTestId("activity-floor").textContent).toBe("Floor Minimal▾")],
  ["activity-search", () => expect(screen.getByTestId("activity-empty").textContent).toBe("Nothing matches.")],
  ["activity-floor-menu", () => expect(screen.getByTestId("activity-floor-menu")).toBeTruthy()],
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

// Opens `hash` against the fixtures page's own server, which answers the old world on #inbox.
function renderFixturesPage(hash: string) {
  window.location.hash = hash;
  render(<App api={fakeApi(parseRoute(hash))} />);
}

async function listedInbox() {
  await screen.findByTestId("page-inbox");
  return within(screen.getByTestId("inbox-list")).queryAllByTestId(/^inbox-row-/);
}

test("Given the fixtures' inbox route When it opens Then it lists exactly the waiting work items, newest first, and no running one", async () => {
  // Given
  const hash = ROUTES.find((route) => route.name === "inbox")!.hash;

  // When
  renderFixturesPage(hash);

  // Then
  const rows = await listedInbox();
  expect(rows.map((row) => row.dataset['testid'])).toEqual(["inbox-row-C-42", "inbox-row-B-57", "inbox-row-C-39", "inbox-row-C-140"]);
  expect(screen.queryByTestId("inbox-row-C-118")).toBeNull();
});

test("Given the linear-failed scene When the inbox opens Then the row of C-135 shows Linear's mark with ENG-212", async () => {
  // Given
  window.location.hash = "#inbox";

  // When
  render(<App api={fakeApi(parseRoute("#inbox"), ["linear-failed"])} />);

  // Then
  const row = await screen.findByTestId("inbox-row-C-135");
  const mark = row.parentElement!.querySelector('.row-links [data-testid="linear-mark"]');
  expect(mark?.closest(".tracker-link")?.textContent).toBe("ENG-212");
});

test("Given the fixtures' inbox route When the row of C-39 is clicked Then the hash names its work item with the way back to Work items", async () => {
  // Given
  const hash = ROUTES.find((route) => route.name === "inbox")!.hash;
  renderFixturesPage(hash);
  await listedInbox();

  // When
  fireEvent.click(screen.getByTestId("inbox-row-C-39"));

  // Then
  await waitFor(() => expect(window.location.hash).toBe("#work-item/C-39/back=issues"));
});

test("Given the fixtures' inbox route When it opens Then each row has a status dot and no factory letter", async () => {
  // Given
  const hash = ROUTES.find((route) => route.name === "inbox")!.hash;

  // When
  renderFixturesPage(hash);

  // Then
  const rows = await listedInbox();
  expect(rows.map((row) => [row.querySelector(".dot") !== null, row.querySelector(".ficon")])).toEqual([[true, null], [true, null], [true, null], [true, null]]);
});

test("Given the fixtures' inbox route with the factories offline When it opens Then it still lists the waiting work items", async () => {
  // Given
  const hash = ROUTES.find((route) => route.name === "inbox")!.hash;
  window.location.hash = hash;
  const api = { ...fakeApi(parseRoute(hash)), getFactories: () => Promise.resolve({ kind: "offline" as const }) };

  // When
  render(<App api={api} />);

  // Then
  const rows = await listedInbox();
  expect(rows.map((row) => row.dataset['testid'])).toEqual(["inbox-row-C-42", "inbox-row-B-57", "inbox-row-C-39", "inbox-row-C-140"]);
});

test("Given the fixtures' inbox-empty route When it opens Then it says Nothing waiting for you and lists no rows", async () => {
  // Given
  const hash = ROUTES.find((route) => route.name === "inbox-empty")!.hash;

  // When
  renderFixturesPage(hash);

  // Then
  expect(await listedInbox()).toEqual([]);
  expect(screen.getByTestId("inbox-empty").textContent).toBe("Nothing waiting for you");
});

test("Given the fixtures' inbox-search route When it opens Then it lists only the work item whose title matches", async () => {
  // Given
  const hash = ROUTES.find((route) => route.name === "inbox-search")!.hash;

  // When
  renderFixturesPage(hash);

  // Then
  await waitFor(async () => expect((await listedInbox()).map((row) => row.dataset['testid'])).toEqual(["inbox-row-C-39"]));
});

test("Given the fixtures' inbox When it is searched by an issue number with # Then it lists only that work item", async () => {
  // Given
  const hash = "#inbox/q=#57";

  // When
  renderFixturesPage(hash);

  // Then
  await waitFor(async () => expect((await listedInbox()).map((row) => row.dataset['testid'])).toEqual(["inbox-row-B-57"]));
});

test("Given the fixtures' inbox When it is searched for text nothing holds Then it says no work items match it", async () => {
  // Given
  const hash = "#inbox/q=zzz";

  // When
  renderFixturesPage(hash);

  // Then
  expect(await screen.findByTestId("inbox-empty")).toHaveProperty("textContent", "No work items match “zzz”");
  expect(await listedInbox()).toEqual([]);
});

test("Given the fixtures' inbox When the person types in the search field Then the address becomes #inbox/q=<text>", async () => {
  // Given
  renderFixturesPage("#inbox");
  const field = await screen.findByRole("textbox", { name: "Search the inbox" });

  // When
  fireEvent.change(field, { target: { value: "snap" } });

  // Then
  await waitFor(() => expect(window.location.hash).toBe("#inbox/q=snap"));
});

test("Given the fixtures' inbox searched When the person clears the search field Then the address goes back to #inbox", async () => {
  // Given
  renderFixturesPage("#inbox/q=snap");
  const field = await screen.findByRole("textbox", { name: "Search the inbox" });

  // When
  fireEvent.change(field, { target: { value: "" } });

  // Then
  await waitFor(() => expect(window.location.hash).toBe("#inbox"));
});

test("Given the fixtures with GitHub unreadable When #work-items/github-error opens Then the GitHub error shows above the listed rows", async () => {
  // When
  renderFixtures("#work-items/github-error");

  // Then
  expect((await screen.findByTestId("work-items-github-error")).textContent).toContain("Run gh auth login");
  await waitFor(() => expect(issueRowIds().length).toBeGreaterThan(0));
});

test("Given the fixtures with a repository GitHub can't read When #work-items/unreadable-repo opens Then the line names it above the listed rows", async () => {
  // When
  renderFixtures("#work-items/unreadable-repo");

  // Then
  expect((await screen.findByTestId("work-items-unreadable-repos")).textContent).toContain("Can’t read example/example");
  await waitFor(() => expect(issueRowIds().length).toBeGreaterThan(0));
});

test("Given the fixtures with no work items When #work-items/empty opens Then it says no work items yet and lists no row", async () => {
  // When
  renderFixtures("#work-items/empty");

  // Then
  expect((await screen.findByTestId("work-items-empty")).textContent).toContain("No work items yet");
  expect(issueRowIds()).toEqual([]);
});

test("Given the old world's #issues with Running chosen When the Floor menu opens Then it lists bugs, core and minimal with their running counts", async () => {
  // Given
  const hash = "#issues/state=run";
  window.location.hash = hash;
  render(<App api={fakeApi(parseRoute(hash))} />);

  // When
  fireEvent.click(await screen.findByTestId("issues-floor"));

  // Then
  const rows = ["bugs", "core", "minimal"].map((key) => [screen.getByTestId(`issues-floor-label-${key}`).textContent, screen.getByTestId(`issues-floor-count-${key}`).textContent]);
  expect(rows).toEqual([
    ["bugs", "1"],
    ["core", "2"],
    ["minimal", "2"],
  ]);
});

test("Given the fixtures' C-39 from Jira ticket LS-412 When its page opens Then it shows Jira's mark, the Jira source line and the ticket in Issues", async () => {
  // Given
  const hash = "#work-item/C-39";

  // When
  renderFixturesPage(hash);

  // Then
  const source = await screen.findByTestId("ticket-source");
  expect(source.textContent).toBe("LS-412 · Jira");
  const mark = document.querySelector('.ticket-links [data-testid="jira-mark"]');
  expect(mark?.closest(".tracker-link")?.textContent).toBe("LS-412");
  const issues = screen.getByRole("region", { name: "Issues" });
  expect([...issues.querySelectorAll(".link-number")].map((n) => n.textContent)).toEqual(["LS-412", "LS-413", "LS-414"]);
  expect(within(issues).queryByTestId("issues-none")).toBeNull();
});

test("Given the fixtures' C-135 from Linear issue ENG-212 When its page opens Then it shows Linear's mark with ENG-212", async () => {
  // Given
  const hash = "#work-item/C-135";

  // When
  renderFixturesPage(hash);

  // Then
  const source = await screen.findByTestId("ticket-source");
  expect(source.textContent).toBe("ENG-212 · Linear");
  const mark = document.querySelector('.ticket-links [data-testid="linear-mark"]');
  expect(mark?.closest(".tracker-link")?.textContent).toBe("ENG-212");
});
