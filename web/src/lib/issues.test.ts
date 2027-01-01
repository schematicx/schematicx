import { describe, expect, it } from "vitest";
import type { FactoryWorkItem, StationInfo, WorkItem, WorkItemStatus } from "../issueTypes";
import {
  filterByStation, floorIssueRows, knownStation, stationCounts, stationFromHash, stationMenu, stationMenuFromHash, type IssueFloor,
  statusCounts, statusMenuFromHash, ISSUE_SORTS, ISSUES_START,
  floorCounts, floorFromHash, floorMenuFromHash, knownFloor, issueEmpty,
  defaultSort, menuFromHash, sortFromHash, sortWorkItems,
  closedLine, issueCounts, issueReason, mergedPullRequest, nextVisibleCount, openLine, openPullRequest, pillCounts, pillFromHash, pillOf, queryFromHash, searchWorkItems, issueRows, visibleRows,
  issuesHash, issuesRouteFromHash, type IssuesRoute,
} from "./issues";

const ticket = (number: number, status: WorkItemStatus): WorkItem => ({
  id: `t${number}`, number, ref: `C-${number}`, links: [], title: `WorkItem ${number}`, repo: "o/r", route: [], currentStation: "build", currentTitle: "Build", status, since: 0, agents: [], pullRequests: [], subIssues: [], stations: {},
});

// The old fixtures' `spawns` scene, cut to what the list line reads: the stations and #150 with Build's spawns out.
const spawnsWorld = (): { stations: StationInfo[]; workItems: WorkItem[] } => {
  const own = (station: string, number: number) => ({ station, number, session: `s-${station}-${number}`, state: "done" as const, startedAt: 0 });
  const parent = { station: "build", number: 1 };
  return {
    stations: [
      { name: "triage", title: "Triage", agent: true },
      { name: "spec", title: "Spec", agent: true },
      { name: "spec_review", title: "Spec review", agent: false },
      { name: "plan", title: "Plan", agent: true },
      { name: "build", title: "Build", agent: true },
      { name: "review", title: "Review", agent: true },
      { name: "fix", title: "Fix", agent: true },
      { name: "merge", title: "Merge", agent: true },
    ],
    workItems: [
      {
        ...ticket(150, "running"),
        id: "150",
        title: "Split the invoice service",
        agents: [
          own("triage", 1),
          own("plan", 1),
          { ...own("build", 1), state: "running" },
          { ...own("review", 1), parent, title: "Check the rounding helper" },
          { ...own("fix", 1), state: "running", parent, title: "Round credits in one place" },
          { ...own("fix", 2), state: "queued", parent, title: "Drop debug lines from the uploader" },
        ],
        waitingOnSpawns: ["fix", "fix"],
      },
    ],
  };
};

describe("issueCounts", () => {
  it("Given one ticket of every status When counted Then every ticket but the done and closed ones is open", () => {
    // Given
    const tickets = (["needs-input", "failed", "running", "idle", "held", "done", "closed"] as WorkItemStatus[]).map((s, i) => ticket(i, s));

    // When
    const { open } = issueCounts(tickets);

    // Then
    expect(open).toBe(5);
  });

  it("Given one ticket of every status When counted Then only needs-input and failed need the person", () => {
    // Given
    const tickets = (["needs-input", "failed", "running", "idle", "held", "done", "closed"] as WorkItemStatus[]).map((s, i) => ticket(i, s));

    // When
    const { needsYou } = issueCounts(tickets);

    // Then
    expect(needsYou).toBe(2);
  });

  it("Given no tickets When counted Then both counts are zero", () => {
    // When
    const counts = issueCounts([]);

    // Then
    expect(counts).toEqual({ open: 0, needsYou: 0 });
  });
});

describe("pillOf", () => {
  it.each([
    ["needs-input", "need"],
    ["failed", "fail"],
    ["running", "run"],
    ["done", "done"],
    ["closed", "done"],
    ["idle", null],
    ["held", null],
  ] as [WorkItemStatus, string | null][])("Given a %s ticket When its pill is chosen Then it is %s", (status, pill) => {
    // When
    const chosen = pillOf(ticket(1, status));

    // Then
    expect(chosen).toBe(pill);
  });
});

describe("issueCounts of a closed ticket", () => {
  it("Given a closed ticket whose station is failed When counted Then it is neither open nor needs the person", () => {
    // Given
    const tickets = [{ ...ticket(1, "closed"), closedReason: "not_planned" as const, stations: { build: { state: "failed" as const } } }];

    // When
    const counts = issueCounts(tickets);

    // Then
    expect(counts).toEqual({ open: 0, needsYou: 0 });
  });
});

describe("closedLine", () => {
  it.each([
    ["not_planned", "Closed on GitHub as not planned"],
    ["completed", "Closed on GitHub"],
    [undefined, "Closed on GitHub"],
  ] as [WorkItem["closedReason"], string][])("Given a closed ticket with reason %s When its line is built Then it reads %s", (closedReason, line) => {
    // Given
    const closed: WorkItem = { ...ticket(1, "closed"), ...(closedReason && { closedReason }) };

    // When
    const text = closedLine(closed);

    // Then
    expect(text).toBe(line);
  });
});

describe("pillCounts", () => {
  it("Given tickets of every status When counted Then each pill counts its own and idle and held count nowhere", () => {
    // Given
    const statuses: WorkItemStatus[] = ["needs-input", "needs-input", "failed", "running", "running", "running", "idle", "held", "done"];
    const tickets = statuses.map((s, i) => ticket(i, s));

    // When
    const counts = pillCounts(tickets);

    // Then
    expect(counts).toEqual({ need: 2, fail: 1, run: 3, done: 1 });
  });
});

describe("issueRows", () => {
  it("Given needs-input tickets that entered their station at different times When listed Then the longest waiting is first", () => {
    // Given
    const tickets = [{ ...ticket(1, "needs-input"), since: 300 }, { ...ticket(2, "needs-input"), since: 100 }, { ...ticket(3, "needs-input"), since: 200 }];

    // When
    const numbers = issueRows(tickets, "need").map((t) => t.number);

    // Then
    expect(numbers).toEqual([2, 3, 1]);
  });

  it("Given tickets of other states When listing one pill Then only that pill's tickets come back", () => {
    // Given
    const tickets = [ticket(1, "failed"), ticket(2, "needs-input"), ticket(3, "idle")];

    // When
    const numbers = issueRows(tickets, "fail").map((t) => t.number);

    // Then
    expect(numbers).toEqual([1]);
  });

  it("Given done tickets merged at different times When listed Then the most recent is first", () => {
    // Given
    const tickets = [{ ...ticket(1, "done"), since: 100 }, { ...ticket(2, "done"), since: 300 }, { ...ticket(3, "done"), since: 200 }];

    // When
    const numbers = issueRows(tickets, "done").map((t) => t.number);

    // Then
    expect(numbers).toEqual([2, 3, 1]);
  });
});

describe("issueRows ties", () => {
  it("Given done tickets with the same since When listed Then the higher ticket number is first", () => {
    // Given
    const tickets = [{ ...ticket(4, "done"), since: 100 }, { ...ticket(9, "done"), since: 100 }, { ...ticket(6, "done"), since: 100 }];

    // When
    const numbers = issueRows(tickets, "done").map((t) => t.number);

    // Then
    expect(numbers).toEqual([9, 6, 4]);
  });

  it("Given running tickets 7 and 3 with the same since When listed Then ticket 3 is first", () => {
    // Given
    const tickets = [{ ...ticket(7, "running"), since: 100 }, { ...ticket(3, "running"), since: 100 }];

    // When
    const numbers = issueRows(tickets, "run").map((t) => t.number);

    // Then
    expect(numbers).toEqual([3, 7]);
  });
});

describe("issueRows narrowing", () => {
  it("Given running tickets at two stations When listing one station with a search and number sort Then only the matches come back, highest first", () => {
    // Given
    const at = (n: number, station: string): WorkItem => ({ ...ticket(n, "running"), title: `Fix ${n}`, currentStation: station });
    const tickets = [at(1, "build"), at(2, "review"), at(3, "build"), at(4, "build"), { ...ticket(5, "done"), title: "Fix 5" }];

    // When
    const numbers = issueRows(tickets, "run", { sort: "number", station: "build", q: "fix" }).map((t) => t.number);

    // Then
    expect(numbers).toEqual([4, 3, 1]);
  });
});

describe("paging done tickets", () => {
  const done = (n: number) => Array.from({ length: n }, (_, i) => ({ ...ticket(i + 1, "done"), since: i + 1 }));

  it("Given 75 done tickets When loading more twice Then 30, 60 and 75 show, newest first", () => {
    // Given
    const rows = issueRows(done(75), "done");

    // When
    const first = 30;
    const second = nextVisibleCount(first, rows.length);
    const third = nextVisibleCount(second, rows.length);

    // Then
    expect([visibleRows(rows, first).length, visibleRows(rows, second).length, visibleRows(rows, third).length]).toEqual([30, 60, 75]);
    expect(visibleRows(rows, first)[0]?.number).toBe(75);
  });

  it("Given 10 done tickets When loading more Then all 10 show and the count does not grow", () => {
    // Given
    const rows = issueRows(done(10), "done");

    // When
    const next = nextVisibleCount(30, rows.length);

    // Then
    expect([visibleRows(rows, 30).length, next]).toEqual([10, 10]);
  });
});

describe("mergedPullRequest", () => {
  const pr = (number: number, merged: boolean, spec: boolean) => ({ number, title: "t", url: "", merged, spec });

  it("Given a merged spec PR and a merged code PR When read Then the code PR number comes back", () => {
    // Given
    const t = { ...ticket(1, "done"), pullRequests: [pr(5, true, false), pr(6, true, true)] };

    // When / Then
    expect(mergedPullRequest(t)).toBe(5);
  });

  it("Given no merged PR When read Then null", () => {
    // Given
    const t = { ...ticket(1, "done"), pullRequests: [pr(5, false, false)] };

    // When / Then
    expect(mergedPullRequest(t)).toBeNull();
  });
});

describe("issueReason", () => {
  it("Given a needs-input ticket with a waiting PR When worded Then it reads Review approved PR #n", () => {
    // When
    const reason = issueReason({ ...ticket(1, "needs-input"), waitingPr: 57 });

    // Then
    expect(reason).toBe("Review approved PR #57");
  });

  it("Given a needs-input ticket without a waiting PR When worded Then it reads Waiting for your reply", () => {
    // When
    const reason = issueReason(ticket(1, "needs-input"));

    // Then
    expect(reason).toBe("Waiting for your reply");
  });

  it("Given a failed ticket When worded Then it gives the fail reason without its closing full stop", () => {
    // When
    const reason = issueReason({ ...ticket(1, "failed"), failReason: "Check failed." });

    // Then
    expect(reason).toBe("Check failed");
  });

  it("Given a running ticket When worded Then it reads Working", () => {
    // When
    const reason = issueReason(ticket(1, "running"));

    // Then
    expect(reason).toBe("Working");
  });
});

describe("issueReason fallbacks", () => {
  it("Given a failed ticket without a fail reason When worded Then it reads Stopped", () => {
    // When
    const reason = issueReason(ticket(1, "failed"));

    // Then
    expect(reason).toBe("Stopped");
  });

  it("Given a failed ticket whose reason ends in several dots When worded Then all trailing dots are removed", () => {
    // When
    const reason = issueReason({ ...ticket(1, "failed"), failReason: "Check failed..." });

    // Then
    expect(reason).toBe("Check failed");
  });

  it("Given an idle ticket When worded Then the reason is empty", () => {
    // When
    const reason = issueReason(ticket(1, "idle"));

    // Then
    expect(reason).toBe("");
  });
});

describe("openLine", () => {
  const STATIONS: StationInfo[] = [
    { name: "build", title: "Build", agent: true },
    { name: "coder", title: "Coder", agent: true },
    { name: "probe", title: "UX probe", agent: true },
  ];

  it("Given a running Build with no spawns out When the list line is written Then it reads Build · Working", () => {
    // When
    const line = openLine(ticket(1, "running"), STATIONS);

    // Then
    expect(line).toBe("Build · Working");
  });

  it("Given Build waits on one Coder spawn When the list line is written Then it reads Build · waiting on 1 at Coder", () => {
    // When
    const line = openLine({ ...ticket(1, "running"), waitingOnSpawns: ["coder"] }, STATIONS);

    // Then
    expect(line).toBe("Build · waiting on 1 at Coder");
  });

  it("Given Build waits on two Coder spawns When the list line is written Then the count reads 2", () => {
    // When
    const line = openLine({ ...ticket(1, "running"), waitingOnSpawns: ["coder", "coder"] }, STATIONS);

    // Then
    expect(line).toBe("Build · waiting on 2 at Coder");
  });

  it("Given Build waits on spawns at two stations When the list line is written Then it names the first spawn's station", () => {
    // When
    const line = openLine({ ...ticket(1, "running"), waitingOnSpawns: ["probe", "coder"] }, STATIONS);

    // Then
    expect(line).toBe("Build · waiting on 2 at UX probe");
  });

  it("Given the fixture work item whose Build has two Fix spawns out When the list line is written Then it names Fix, never Implementer", () => {
    // Given
    const world = spawnsWorld();
    const spawning = world.workItems.find((t) => t.id === "150")!;

    // When
    const line = openLine(spawning, world.stations);

    // Then
    expect(line).toBe("Build · waiting on 2 at Fix");
    expect(line).not.toContain("Implementer");
  });
});

describe("openLine of a held work item", () => {
  const held = (patch: Partial<WorkItem>): WorkItem => ({ ...ticket(1, "held"), currentStation: "triage", currentTitle: "Triage", ...patch });

  it("Given a held work item at Triage with blocker 12 When the list line is written Then it reads Triage · Blocked by #12", () => {
    // When
    const line = openLine(held({ blockers: [12] }), []);

    // Then
    expect(line).toBe("Triage · Blocked by #12");
  });

  it("Given a held work item at Triage with blockers 12 and 14 When the list line is written Then it reads Triage · Blocked by #12 and 1 more", () => {
    // When
    const line = openLine(held({ blockers: [12, 14] }), []);

    // Then
    expect(line).toBe("Triage · Blocked by #12 and 1 more");
  });

  it("Given a held work item with a held reason and a blocker When the list line is written Then it reads Triage · Held by a blocker", () => {
    // When
    const line = openLine(held({ heldReason: "Waiting on the schema", blockers: [12] }), []);

    // Then
    expect(line).toBe("Triage · Held by a blocker");
  });

  it("Given a held work item with no reason and no blockers When the list line is written Then it reads Triage with no trailing dot", () => {
    // When
    const line = openLine(held({}), []);

    // Then
    expect(line).toBe("Triage");
  });

  it("Given an idle work item at Build When the list line is written Then it reads Build with no trailing dot", () => {
    // When
    const line = openLine(ticket(1, "idle"), []);

    // Then
    expect(line).toBe("Build");
  });
});

describe("held work items in the lists", () => {
  const held = { ...ticket(1, "held"), blockers: [12] };
  const idle = ticket(2, "idle");
  const running = ticket(3, "running");

  it("Given a held, an idle and a running work item When each status lists its rows Then only All lists the held one and no list holds the idle one", () => {
    // When
    const listed = (["all", "need", "fail", "run", "done"] as const).map((pill) => issueRows([held, idle, running], pill).map((t) => t.number));

    // Then
    expect(listed).toEqual([[1, 3], [], [], [3], []]);
  });

  it("Given a held, an idle and a running work item When the statuses are counted Then All counts the held one and no other status does", () => {
    // Given
    const onCore = [held, idle, running].map((t): FactoryWorkItem => ({ factory: "core", workItem: t }));

    // When
    const counts = statusCounts(onCore, null, null);

    // Then
    expect(counts).toEqual({ all: 2, need: 0, fail: 0, run: 1, done: 0 });
  });

  it("Given an older done work item and a held one When All is sorted longest waiting Then the held row comes before the done one", () => {
    // Given
    const done = { ...ticket(4, "done"), since: -10 };

    // When
    const listed = issueRows([done, held], "all", { sort: "waiting" });

    // Then
    expect(listed.map((t) => t.number)).toEqual([1, 4]);
  });
});

describe("openPullRequest", () => {
  it("Given a merged and an open pull request When asked Then the open one's number comes back", () => {
    // Given
    const pr = (number: number, merged: boolean) => ({ number, title: "t", url: "", merged, spec: false });
    const t = { ...ticket(1, "running"), pullRequests: [pr(4, true), pr(5, false)] };

    // When
    const number = openPullRequest(t);

    // Then
    expect(number).toBe(5);
  });

  it("Given no pull request When asked Then it is null", () => {
    // When
    const number = openPullRequest(ticket(1, "running"));

    // Then
    expect(number).toBeNull();
  });
});

describe("pillFromHash", () => {
  it.each([
    ["#issues", "all"],
    ["#issues/state=need", "need"],
    ["#issues/state=fail", "fail"],
    ["#issues/factory=core/state=run", "run"],
    ["#issues/state=done", "done"],
    ["#issues/state=nonsense", "all"],
    ["#issues/state=bogus", "all"],
    ["#issues/factory=core", "all"],
  ])("Given the route %s When parsed Then the pill is %s", (hash, pill) => {
    // When
    const parsed = pillFromHash(hash);

    // Then
    expect(parsed).toBe(pill);
  });
});

describe("sortFromHash and menuFromHash", () => {
  it.each([
    ["#issues", null],
    ["#issues/factory=core/sort=number", "number"],
    ["#issues/sort=recent/state=fail", "recent"],
    ["#issues/sort=waiting", "waiting"],
    ["#issues/sort=nonsense", null],
  ])("Given the route %s When parsed Then the sort is %s", (hash, sort) => {
    // When
    const parsed = sortFromHash(hash);

    // Then
    expect(parsed).toBe(sort);
  });

  it.each([
    ["#issues", false],
    ["#issues/factory=core/sort-menu", true],
    ["#issues/sort=number", false],
  ])("Given the route %s When parsed Then the menu open is %s", (hash, open) => {
    // When
    const parsed = menuFromHash(hash);

    // Then
    expect(parsed).toBe(open);
  });
});

describe("defaultSort", () => {
  it.each([
    ["done", "recent"],
    ["all", "waiting"],
    ["need", "waiting"],
    ["fail", "waiting"],
    ["run", "waiting"],
  ] as const)("Given the %s pill When the default is asked Then it is %s", (pill, sort) => {
    // When
    const chosen = defaultSort(pill);

    // Then
    expect(chosen).toBe(sort);
  });
});

describe("sortWorkItems", () => {
  const rows = [
    { ...ticket(5, "running"), since: 200 },
    { ...ticket(9, "running"), since: 100 },
    { ...ticket(2, "running"), since: 200 },
    { ...ticket(7, "running"), since: 300 },
  ];
  const numbers = (sort: "waiting" | "recent" | "number") => sortWorkItems(rows, sort).map((t) => t.number);

  it("Given tickets with tied since When sorted by waiting Then since ascending with ties by number ascending", () => {
    // When
    const sorted = numbers("waiting");

    // Then
    expect(sorted).toEqual([9, 2, 5, 7]);
  });

  it("Given tickets with tied since When sorted by recent Then since descending with ties by number descending", () => {
    // When
    const sorted = numbers("recent");

    // Then
    expect(sorted).toEqual([7, 5, 2, 9]);
  });

  it("Given tickets When sorted by number Then the highest number is first", () => {
    // When
    const sorted = numbers("number");

    // Then
    expect(sorted).toEqual([9, 7, 5, 2]);
  });

  it("Given tickets When sorted Then the input order is left alone", () => {
    // When
    sortWorkItems(rows, "number");

    // Then
    expect(rows.map((t) => t.number)).toEqual([5, 9, 2, 7]);
  });

  const issueless = (n: number, since = 0): WorkItem => ({ ...ticket(n, "running"), id: `w${n}`, number: undefined, since });
  const refs = (list: WorkItem[], sort: "waiting" | "recent" | "number") => sortWorkItems(list, sort).map((t) => t.ref);

  it.each([
    ["waiting", "C-39 without an issue among #38 and #40", [issueless(39), ticket(40, "running"), ticket(38, "running")], ["C-38", "C-39", "C-40"]],
    ["recent", "C-39 without an issue among #38 and #40", [ticket(38, "running"), issueless(39), ticket(40, "running")], ["C-40", "C-39", "C-38"]],
    ["waiting", "C-39 and C-135 without an issue", [issueless(135), issueless(39)], ["C-39", "C-135"]],
    ["recent", "C-39 and C-135 without an issue", [issueless(39), issueless(135)], ["C-135", "C-39"]],
  ] as const)("Given work items with the same since When sorted by %s with %s Then they are in numeric ref order", (sort, _, list, expected) => {
    // When
    const sorted = refs([...list], sort);

    // Then
    expect(sorted).toEqual(expected);
  });

  it.each([
    ["waiting", ["C-135", "C-39"]],
    ["recent", ["C-39", "C-135"]],
  ] as const)("Given C-39 entered later than C-135, both without an issue, When sorted by %s Then since decides before the ref (%j)", (sort, expected) => {
    // Given
    const list = [issueless(39, 200), issueless(135, 100)];

    // When
    const sorted = refs(list, sort);

    // Then
    expect(sorted).toEqual(expected);
  });

  it.each([
    ["waiting", ["C-1", "C-2", "C-3"]],
    ["recent", ["C-3", "C-2", "C-1"]],
  ] as const)("Given C-1 from #600, C-2 without an issue and C-3 from #500 with the same since When sorted by %s Then every input order gives %j", (sort, expected) => {
    // Given
    const a = { ...ticket(600, "running"), ref: "C-1" };
    const b = issueless(2);
    const c = { ...ticket(500, "running"), ref: "C-3" };
    const inputs = [[a, b, c], [a, c, b], [b, a, c], [b, c, a], [c, a, b], [c, b, a]];

    // When
    const sorted = inputs.map((list) => refs(list, sort));

    // Then
    expect(sorted).toEqual(inputs.map(() => expected));
  });

  it("Given C-1 from #600 and C-3 from #500 When sorted by number Then #600 comes first", () => {
    // Given
    const list = [{ ...ticket(500, "running"), ref: "C-3" }, { ...ticket(600, "running"), ref: "C-1" }];

    // When
    const sorted = refs(list, "number");

    // Then
    expect(sorted).toEqual(["C-1", "C-3"]);
  });

  it("Given work items with and without an issue When sorted by number Then those without an issue come last, highest ref first", () => {
    // Given
    const list = [issueless(39), ticket(2, "running"), issueless(135), ticket(9, "running")];

    // When
    const sorted = refs(list, "number");

    // Then
    expect(sorted).toEqual(["C-9", "C-2", "C-135", "C-39"]);
  });
});

describe("queryFromHash", () => {
  it.each([
    ["#issues", ""],
    ["#issues/factory=core/q=login", "login"],
    ["#issues/q=fix%20bug/state=fail", "fix bug"],
    ["#issues/q=%E0%A4%A", "%E0%A4%A"],
  ])("Given the route %s When parsed Then the query is %j", (hash, query) => {
    // When
    const parsed = queryFromHash(hash);

    // Then
    expect(parsed).toBe(query);
  });
});

describe("searchWorkItems", () => {
  const rows = [{ ...ticket(12, "failed"), title: "Fix **login**" }, { ...ticket(130, "failed"), title: "Add export" }];

  it("Given rows When searching a title fragment in other case Then the matching rows are kept", () => {
    // When
    const found = searchWorkItems(rows, "LOGIN");

    // Then
    expect(found.map((t) => t.number)).toEqual([12]);
  });

  it("Given rows When searching a number with a leading hash Then rows whose number contains it are kept", () => {
    // When
    const found = searchWorkItems(rows, "#13");

    // Then
    expect(found.map((t) => t.number)).toEqual([130]);
  });

  it("Given work item C-3 from issue 57 and C-4 When searching C-3 Then only C-3 is kept", () => {
    // Given
    const refs = [{ ...ticket(57, "failed"), ref: "C-3" }, { ...ticket(58, "failed"), ref: "C-4" }];

    // When
    const found = searchWorkItems(refs, "C-3");

    // Then
    expect(found.map((t) => t.ref)).toEqual(["C-3"]);
  });

  it("Given work items C-3 and C-4 When searching the unknown ref C-9 Then none are kept", () => {
    // Given
    const refs = [{ ...ticket(57, "failed"), ref: "C-3" }, { ...ticket(58, "failed"), ref: "C-4" }];

    // When
    const found = searchWorkItems(refs, "C-9");

    // Then
    expect(found).toEqual([]);
  });

  it("Given rows When the query is blank Then every row is kept", () => {
    // When
    const found = searchWorkItems(rows, "  ");

    // Then
    expect(found).toEqual(rows);
  });

  it("Given rows When nothing matches Then none are kept", () => {
    // When
    const found = searchWorkItems(rows, "zzz");

    // Then
    expect(found).toEqual([]);
  });
});

describe("station helpers", () => {
  const stations: StationInfo[] = [
    { name: "spec", title: "Spec", agent: true },
    { name: "build", title: "Build", agent: true },
    { name: "merge", title: "Merge", agent: false },
  ];
  const at = (number: number, status: WorkItemStatus, currentStation: string): WorkItem => ({ ...ticket(number, status), currentStation });
  const tickets = [at(1, "running", "build"), at(2, "running", "build"), at(3, "running", "spec"), at(4, "failed", "build"), at(5, "done", "merge")];
  const onCore = tickets.map((t): FactoryWorkItem => ({ factory: "core", workItem: t }));

  it("Given tickets in several states When counted for Running Then only running tickets count per station, zero included", () => {
    // When
    const counts = stationCounts(onCore, "run", null, stations);

    // Then
    expect(counts).toEqual({ all: 3, byStation: { spec: 1, build: 2, merge: 0 } });
  });

  it("Given tickets in several states When counted for Done Then the other states are ignored", () => {
    // When
    const counts = stationCounts(onCore, "done", null, stations);

    // Then
    expect(counts).toEqual({ all: 1, byStation: { spec: 0, build: 0, merge: 1 } });
  });

  it("Given rows When filtered by a station Then only rows at it remain", () => {
    // When
    const rows = filterByStation(tickets, "spec");

    // Then
    expect(rows.map((t) => t.number)).toEqual([3]);
  });

  it("Given rows When the station is null Then every row remains", () => {
    // When
    const rows = filterByStation(tickets, null);

    // Then
    expect(rows).toEqual(tickets);
  });

  it.each([
    ["#issues", null],
    ["#issues/factory=core/station=build", "build"],
    ["#issues/station=spec/state=fail", "spec"],
    ["#issues/station=", null],
  ])("Given the route %s When parsed Then the station is %s", (hash, slug) => {
    // When
    const parsed = stationFromHash(hash);

    // Then
    expect(parsed).toBe(slug);
  });

  it.each([
    ["#issues", false],
    ["#issues/factory=core/station-menu", true],
    ["#issues/station=build", false],
    ["#issues/sort-menu", false],
  ])("Given the route %s When parsed Then the station menu open is %s", (hash, open) => {
    // When
    const parsed = stationMenuFromHash(hash);

    // Then
    expect(parsed).toBe(open);
  });

  it("Given a slug the factory lacks When checked Then it falls back to null", () => {
    // When
    const known = knownStation("ghost", stations);

    // Then
    expect(known).toBeNull();
  });

  it("Given a slug the factory has When checked Then it is kept", () => {
    // When
    const known = knownStation("build", stations);

    // Then
    expect(known).toBe("build");
  });
});

describe("station helpers across floors", () => {
  const floors: IssueFloor[] = [
    { key: "bugs", name: "Bugs", stations: [{ name: "triage", title: "Bug triage", agent: true }, { name: "fix", title: "Fix", agent: true }] },
    {
      key: "core",
      name: "Core",
      stations: [
        { name: "triage", title: "Triage", agent: true },
        { name: "spec", title: "Spec", agent: true },
        { name: "spec_review", title: "Spec review", agent: false },
        { name: "build", title: "Build", agent: true },
      ],
    },
  ];
  const on = (factory: string, number: number, status: WorkItemStatus, currentStation: string): FactoryWorkItem => ({ factory, workItem: { ...ticket(number, status), currentStation } });
  const tickets = [on("bugs", 1, "running", "triage"), on("bugs", 2, "running", "fix"), on("core", 1, "running", "triage"), on("core", 3, "running", "build"), on("core", 4, "failed", "triage")];

  it("Given floors bugs (triage, fix) and core (triage, spec, build) When the menu is built Then it lists triage, fix, spec, build once each in that order", () => {
    // When
    const menu = stationMenu(floors);

    // Then
    expect(menu.map((s) => s.name)).toEqual(["triage", "fix", "spec", "build"]);
  });

  it("Given a station name on two floors with different titles When the menu is built Then it takes the first floor's title", () => {
    // When
    const menu = stationMenu(floors);

    // Then
    expect(menu.find((s) => s.name === "triage")?.title).toBe("Bug triage");
  });

  it("Given a wait station on a floor When the menu is built Then it is left out", () => {
    // When
    const menu = stationMenu(floors);

    // Then
    expect(menu.some((s) => s.name === "spec_review")).toBe(false);
  });

  it("Given running triage tickets on both floors When Running rows are narrowed to triage Then both floors' triage tickets come back and the count agrees", () => {
    // Given
    const menu = stationMenu(floors);

    // When
    const rows = floorIssueRows(tickets, "run", { station: "triage" });

    // Then
    const counts = stationCounts(tickets, "run", null, menu);
    expect([rows.map((r) => `${r.factory}/${r.workItem.id}`), counts.byStation['triage']]).toEqual([["bugs/t1", "core/t1"], 2]);
  });

  it("Given a station only bugs has When checked against the merged menu Then it is kept", () => {
    // When
    const known = knownStation("fix", stationMenu(floors));

    // Then
    expect(known).toBe("fix");
  });

  it("Given the route #issues/factory=bugs/station=build When parsed Then the station is build whatever the factory segment", () => {
    // When
    const parsed = stationFromHash("#issues/factory=bugs/station=build");

    // Then
    expect(parsed).toBe("build");
  });
});

describe("issuesHash", () => {
  const START: IssuesRoute = { pill: "all", q: "", floor: null, station: null, sort: null, sortMenu: false, stationMenu: false, statusMenu: false, floorMenu: false };

  it("Given every field at its default When written Then the hash is exactly #issues", () => {
    // Given
    const route = START;

    // When
    const hash = issuesHash(route);

    // Then
    expect(hash).toBe("#issues");
  });

  it("Given ISSUES_START When written Then the hash is exactly #issues", () => {
    // When
    const hash = issuesHash(ISSUES_START);

    // Then
    expect(hash).toBe("#issues");
  });

  it("Given the Needs you status When written Then the hash is #issues/state=need", () => {
    // Given
    const route: IssuesRoute = { ...START, pill: "need" };

    // When
    const hash = issuesHash(route);

    // Then
    expect(hash).toBe("#issues/state=need");
  });

  it("Given each field set When written Then the segments come in the documented order", () => {
    // Given
    const route: IssuesRoute = { pill: "fail", q: "log", floor: "bugs", station: "build", sort: "number", sortMenu: true, stationMenu: true, statusMenu: true, floorMenu: true };

    // When
    const hash = issuesHash(route);

    // Then
    expect(hash).toBe("#issues/state=fail/q=log/floor=bugs/station=build/sort=number/sort-menu/station-menu/status-menu/floor-menu");
  });

  it("Given only the pill changed When written Then only the state segment is added", () => {
    // Given
    const route: IssuesRoute = { ...START, pill: "run" };

    // When
    const hash = issuesHash(route);

    // Then
    expect(hash).toBe("#issues/state=run");
  });

  it("Given only the search changed When written Then only the q segment is added", () => {
    // Given
    const route: IssuesRoute = { ...START, q: "abc" };

    // When
    const hash = issuesHash(route);

    // Then
    expect(hash).toBe("#issues/q=abc");
  });

  it("Given q and station with a slash, a question mark and a space When written and read back Then the same route returns", () => {
    // Given
    const route: IssuesRoute = { pill: "done", q: "a/b c?d", floor: null, station: "x/y?z w", sort: "recent", sortMenu: false, stationMenu: true, statusMenu: false, floorMenu: false };

    // When
    const read = issuesRouteFromHash(issuesHash(route));

    // Then
    expect(read).toEqual(route);
  });

  it("Given q a/b c and a non-ASCII station When written and read back Then the same route returns", () => {
    // Given
    const route: IssuesRoute = { ...START, q: "a/b c", station: "åäö" };

    // When
    const read = issuesRouteFromHash(issuesHash(route));

    // Then
    expect(read).toEqual(route);
  });

  it("Given a non-ASCII query When written and read back Then the same route returns", () => {
    // Given
    const route: IssuesRoute = { ...START, pill: "run", q: "åäö", sortMenu: true };

    // When
    const read = issuesRouteFromHash(issuesHash(route));

    // Then
    expect(read).toEqual(route);
  });

  it("Given the clean start When written and read back Then the same route returns", () => {
    // Given
    const route = START;

    // When
    const read = issuesRouteFromHash(issuesHash(route));

    // Then
    expect(read).toEqual(route);
  });

  it("Given an #activity hash When read as an Issues route Then it is null", () => {
    // When
    const read = issuesRouteFromHash("#activity");

    // Then
    expect(read).toBeNull();
  });

  it("Given the route #issues/status-menu When read Then only the Status menu is open", () => {
    // When
    const read = issuesRouteFromHash("#issues/status-menu");

    // Then
    expect(read).toEqual({ ...START, statusMenu: true });
  });

  it("Given only the Status menu open When written Then the hash is #issues/status-menu", () => {
    // Given
    const route: IssuesRoute = { ...START, statusMenu: true };

    // When
    const hash = issuesHash(route);

    // Then
    expect(hash).toBe("#issues/status-menu");
  });

  it("Given the old link #issues/state=run/station=review/sort=number When read Then Running, review and Number apply with every menu closed", () => {
    // When
    const read = issuesRouteFromHash("#issues/state=run/station=review/sort=number");

    // Then
    expect(read).toEqual({ ...START, pill: "run", station: "review", sort: "number" });
  });
});

describe("statusMenuFromHash", () => {
  it.each([
    ["#issues", false],
    ["#issues/status-menu", true],
    ["#issues/station-menu", false],
    ["#issues/state=fail/status-menu", true],
  ])("Given the route %s When parsed Then the Status menu open is %s", (hash, open) => {
    // When
    const parsed = statusMenuFromHash(hash);

    // Then
    expect(parsed).toBe(open);
  });
});

describe("ISSUE_SORTS", () => {
  it("Given the sort options When read Then they are Longest waiting, Newest and Number with the keys waiting, recent and number", () => {
    // When
    const options = ISSUE_SORTS.map(({ key, label }) => [key, label]);

    // Then
    expect(options).toEqual([["waiting", "Longest waiting"], ["recent", "Newest"], ["number", "Number"]]);
  });
});

describe("statusCounts", () => {
  const at = (number: number, status: WorkItemStatus, currentStation: string): WorkItem => ({ ...ticket(number, status), currentStation });
  const tickets = [
    at(1, "needs-input", "review"),
    at(2, "failed", "build"),
    at(3, "failed", "review"),
    at(4, "running", "review"),
    at(5, "running", "review"),
    at(6, "done", "review"),
    at(7, "closed", "review"),
    at(8, "idle", "review"),
    at(9, "done", "build"),
  ];
  const onCore = tickets.map((t): FactoryWorkItem => ({ factory: "core", workItem: t }));

  it("Given tickets at two stations When counted at review Then each status counts only review's tickets, Done included", () => {
    // When
    const counts = statusCounts(onCore, null, "review");

    // Then
    expect(counts).toEqual({ all: 6, need: 1, fail: 1, run: 2, done: 2 });
  });

  it("Given tickets at two stations When counted with no station Then each status counts every ticket", () => {
    // When
    const counts = statusCounts(onCore, null, null);

    // Then
    expect(counts).toEqual({ all: 8, need: 1, fail: 2, run: 2, done: 3 });
  });

  it("Given a station When each status count is compared with the rows that status lists there Then they are equal", () => {
    // When
    const counts = statusCounts(onCore, null, "review");

    // Then
    const listed = { all: 0, need: 0, fail: 0, run: 0, done: 0 };
    for (const pill of ["all", "need", "fail", "run", "done"] as const) listed[pill] = issueRows(tickets, pill, { station: "review" }).length;
    expect(counts).toEqual(listed);
  });
});

describe("floor filter", () => {
  const FLOORS: IssueFloor[] = [
    { key: "bugs", name: "Bugs", stations: [{ name: "triage", title: "Triage", agent: true }, { name: "fix", title: "Fix", agent: true }] },
    { key: "core", name: "Core", stations: [{ name: "triage", title: "Triage", agent: true }, { name: "build", title: "Build", agent: true }] },
  ];
  const on = (factory: string, number: number, status: WorkItemStatus, currentStation: string): FactoryWorkItem => ({ factory, workItem: { ...ticket(number, status), currentStation } });
  const TICKETS = [
    on("bugs", 1, "running", "triage"),
    on("bugs", 2, "running", "fix"),
    on("bugs", 3, "failed", "triage"),
    on("bugs", 4, "needs-input", "triage"),
    on("core", 5, "running", "triage"),
    on("core", 6, "running", "build"),
    on("core", 7, "failed", "build"),
    on("core", 8, "done", "triage"),
    on("core", 9, "running", "triage"),
  ];
  const ids = (rows: FactoryWorkItem[]) => rows.map((r) => `${r.factory}/${r.workItem.id}`);
  const FLOOR_OPTIONS = [null, "bugs", "core"];
  const STATION_OPTIONS = [null, "triage", "fix", "build"];
  const PILLS = ["all", "need", "fail", "run", "done"] as const;

  it("Given running tickets on bugs and core When Running rows are narrowed to bugs Then only bugs' running tickets come back", () => {
    // When
    const rows = floorIssueRows(TICKETS, "run", { floor: "bugs" });

    // Then
    expect(ids(rows)).toEqual(["bugs/t1", "bugs/t2"]);
  });

  it("Given triage tickets on both floors When Running rows are narrowed to core and triage Then only core's running triage tickets come back", () => {
    // When
    const rows = floorIssueRows(TICKETS, "run", { floor: "core", station: "triage" });

    // Then
    expect(ids(rows)).toEqual(["core/t5", "core/t9"]);
  });

  it("Given no floor chosen When Running rows are listed Then the running tickets of both floors come back", () => {
    // When
    const rows = floorIssueRows(TICKETS, "run", { floor: null });

    // Then
    expect(ids(rows)).toEqual(["bugs/t1", "bugs/t2", "core/t5", "core/t6", "core/t9"]);
  });

  it("Given core and triage chosen When the statuses are counted Then each counts only core's tickets at triage", () => {
    // When
    const counts = statusCounts(TICKETS, "core", "triage");

    // Then
    expect(counts).toEqual({ all: 3, need: 0, fail: 0, run: 2, done: 1 });
  });

  it("Given Running and triage chosen When the floors are counted Then each floor counts its running triage tickets and All counts both", () => {
    // When
    const counts = floorCounts(TICKETS, "run", "triage", FLOORS);

    // Then
    expect(counts).toEqual({ all: 3, byFloor: { bugs: 1, core: 2 } });
  });

  it("Given Running and no station chosen When the floors are counted Then each floor counts all its running tickets", () => {
    // When
    const counts = floorCounts(TICKETS, "run", null, FLOORS);

    // Then
    expect(counts).toEqual({ all: 5, byFloor: { bugs: 2, core: 3 } });
  });

  it("Given Running and bugs chosen When the stations are counted Then each station counts bugs' running tickets there and All counts bugs' running tickets", () => {
    // When
    const counts = stationCounts(TICKETS, "run", "bugs", stationMenu(FLOORS));

    // Then
    expect(counts).toEqual({ all: 2, byStation: { triage: 1, fix: 1, build: 0 } });
  });

  it("Given core and triage chosen When every status count is compared with the rows that status lists Then they are equal", () => {
    // When
    const counts = statusCounts(TICKETS, "core", "triage");

    // Then
    const listed = { all: 0, need: 0, fail: 0, run: 0, done: 0 };
    for (const pill of PILLS) listed[pill] = floorIssueRows(TICKETS, pill, { floor: "core", station: "triage" }).length;
    expect(counts).toEqual(listed);
  });

  it("Given Running and triage chosen When every floor count is compared with the rows that floor lists Then they are equal", () => {
    // When
    const counts = floorCounts(TICKETS, "run", "triage", FLOORS);

    // Then
    const counted = FLOOR_OPTIONS.map((key) => (key === null ? counts.all : counts.byFloor[key]));
    const listed = FLOOR_OPTIONS.map((floor) => floorIssueRows(TICKETS, "run", { floor, station: "triage" }).length);
    expect(counted).toEqual(listed);
  });

  it("Given Running and core chosen When every station count is compared with the rows that station lists Then they are equal", () => {
    // When
    const counts = stationCounts(TICKETS, "run", "core", stationMenu(FLOORS));

    // Then
    const counted = STATION_OPTIONS.map((name) => (name === null ? counts.all : counts.byStation[name]));
    const listed = STATION_OPTIONS.map((station) => floorIssueRows(TICKETS, "run", { floor: "core", station }).length);
    expect(counted).toEqual(listed);
  });

  it("Given a floor key the building has When checked Then it is kept", () => {
    // When
    const known = knownFloor("bugs", FLOORS);

    // Then
    expect(known).toBe("bugs");
  });

  it("Given a floor key the building lacks When checked Then it falls back to null", () => {
    // When
    const known = knownFloor("unknown", FLOORS);

    // Then
    expect(known).toBeNull();
  });

  it.each([
    ["#issues", null],
    ["#issues/floor=bugs", "bugs"],
    ["#issues/state=fail/floor=core/station=build", "core"],
    ["#issues/floor=", null],
    ["#issues/floor=docs%20site", "docs site"],
    ["#issues/floor-menu", null],
  ])("Given the route %s When parsed Then the floor is %s", (hash, key) => {
    // When
    const parsed = floorFromHash(hash);

    // Then
    expect(parsed).toBe(key);
  });

  it.each([
    ["#issues", false],
    ["#issues/floor-menu", true],
    ["#issues/floor=bugs", false],
    ["#issues/station-menu", false],
  ])("Given the route %s When parsed Then the Floor menu open is %s", (hash, open) => {
    // When
    const parsed = floorMenuFromHash(hash);

    // Then
    expect(parsed).toBe(open);
  });

  it("Given the route #issues/floor-menu When read Then only the Floor menu is open", () => {
    // When
    const read = issuesRouteFromHash("#issues/floor-menu");

    // Then
    expect(read).toEqual({ ...ISSUES_START, floorMenu: true });
  });

  it("Given a link of Go's Issues page with factory=full and factory-menu When read Then floor full is chosen and its menu open", () => {
    // Given
    const hash = "#issues/factory=full/factory-menu";

    // When
    const read = issuesRouteFromHash(hash);

    // Then
    expect(read).toEqual({ ...ISSUES_START, floor: "full", floorMenu: true });
  });

  it("Given a link with both floor=core and factory=full When read Then floor= wins", () => {
    // Given
    const hash = "#issues/factory=full/floor=core";

    // When
    const read = issuesRouteFromHash(hash);

    // Then
    expect(read?.floor).toBe("core");
  });

  it("Given a link of Go's Issues page with factory=full When read and written again Then the hash is #issues/floor=full", () => {
    // Given
    const hash = "#issues/factory=full";

    // When
    const rewritten = issuesHash(issuesRouteFromHash(hash) ?? ISSUES_START);

    // Then
    expect(rewritten).toBe("#issues/floor=full");
  });

  it("Given the bugs floor chosen When written Then the hash is #issues/floor=bugs", () => {
    // Given
    const route: IssuesRoute = { ...ISSUES_START, floor: "bugs" };

    // When
    const hash = issuesHash(route);

    // Then
    expect(hash).toBe("#issues/floor=bugs");
  });

  it("Given All floors chosen When written Then the hash has no floor segment", () => {
    // Given
    const route: IssuesRoute = { ...ISSUES_START, pill: "run", floor: null };

    // When
    const hash = issuesHash(route);

    // Then
    expect(hash).toBe("#issues/state=run");
  });
});

describe("issueEmpty", () => {
  it("Given only a status and no search When the empty text is chosen Then it is the status's own text", () => {
    // When
    const empty = issueEmpty("run", "  ", null, null);

    // Then
    expect(empty).toEqual({ title: "Nothing running", sub: "Work items being worked on show up here." });
  });

  it("Given a floor chosen and no search When the empty text is chosen Then the title says nothing matches and the subline names the status and floor", () => {
    // When
    const empty = issueEmpty("run", "", "Core", null);

    // Then
    expect(empty).toEqual({ title: "No work items match", sub: "in Running on Core" });
  });

  it("Given a floor, a station and a search When the empty text is chosen Then the title quotes the search and the subline names status, floor and station", () => {
    // When
    const empty = issueEmpty("fail", " zzz ", "Bugs", "Triage");

    // Then
    expect(empty).toEqual({ title: "No work items match “zzz”", sub: "in Failed on Bugs at Triage" });
  });

  it("Given All and a search When the empty text is chosen Then the title quotes the search and the subline says in any status", () => {
    // When
    const empty = issueEmpty("all", "zzz", null, null);

    // Then
    expect(empty).toEqual({ title: "No work items match “zzz”", sub: "in any status" });
  });

  it("Given All, a floor and a station When the empty text is chosen Then the subline says in any status on the floor at the station", () => {
    // When
    const empty = issueEmpty("all", "", "Bugs", "Triage");

    // Then
    expect(empty).toEqual({ title: "No work items match", sub: "in any status on Bugs at Triage" });
  });

  it("Given All with no search, floor or station When the empty text is chosen Then it says no work items yet", () => {
    // When
    const empty = issueEmpty("all", "", null, null);

    // Then
    expect(empty).toEqual({ title: "No work items yet", sub: "Work items show up here when a trigger starts one." });
  });
});

describe("issueRows in All", () => {
  const rows = [
    { ...ticket(1, "done"), since: 50 },
    { ...ticket(2, "running"), since: 300 },
    { ...ticket(3, "needs-input"), since: 100 },
    { ...ticket(4, "closed"), since: 400 },
    { ...ticket(5, "failed"), since: 200 },
    { ...ticket(6, "idle"), since: 10 },
  ];
  const numbers = (list: WorkItem[]) => list.map((t) => t.number);

  it("Given open and done work items When All is sorted longest waiting Then the open rows come first oldest first and then the done rows oldest first", () => {
    // When
    const listed = issueRows(rows, "all", { sort: "waiting" });

    // Then
    expect(numbers(listed)).toEqual([3, 5, 2, 1, 4]);
  });

  it("Given open and done work items When All is sorted newest Then the open rows come first newest first and then the done rows newest first", () => {
    // When
    const listed = issueRows(rows, "all", { sort: "recent" });

    // Then
    expect(numbers(listed)).toEqual([2, 5, 3, 4, 1]);
  });

  it("Given open and done work items When All is sorted by number Then done and open rows mix, highest number first", () => {
    // When
    const listed = issueRows(rows, "all", { sort: "number" });

    // Then
    expect(numbers(listed)).toEqual([5, 4, 3, 2, 1]);
  });

  it("Given open and done work items When All is listed without a sort Then it sorts longest waiting", () => {
    // When
    const listed = issueRows(rows, "all");

    // Then
    expect(numbers(listed)).toEqual([3, 5, 2, 1, 4]);
  });
});

describe("floor and station counts in All", () => {
  const FLOORS: IssueFloor[] = [
    { key: "bugs", name: "Bugs", stations: [{ name: "triage", title: "Triage", agent: true }] },
    { key: "core", name: "Core", stations: [{ name: "build", title: "Build", agent: true }] },
  ];
  const on = (factory: string, number: number, status: WorkItemStatus, currentStation: string): FactoryWorkItem => ({ factory, workItem: { ...ticket(number, status), currentStation } });
  const TICKETS = [
    on("bugs", 1, "running", "triage"),
    on("bugs", 2, "done", "triage"),
    on("bugs", 3, "idle", "triage"),
    on("core", 4, "failed", "build"),
    on("core", 5, "needs-input", "triage"),
  ];

  it("Given work items of every status on two floors When the floors are counted in All Then each floor counts its work items of any status", () => {
    // When
    const counts = floorCounts(TICKETS, "all", null, FLOORS);

    // Then
    expect(counts).toEqual({ all: 4, byFloor: { bugs: 2, core: 2 } });
  });

  it("Given work items of every status on two floors When the stations are counted in All Then each station counts its work items of any status", () => {
    // When
    const counts = stationCounts(TICKETS, "all", null, stationMenu(FLOORS));

    // Then
    expect(counts).toEqual({ all: 4, byStation: { triage: 3, build: 1 } });
  });
});
