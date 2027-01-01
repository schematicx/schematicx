import { describe, expect, it } from "vitest";
import type { StationInfo, StationState, WorkItem, WorkItemStatus } from "../issueTypes";
import { INBOX_START, inboxHash, inboxItems, inboxRouteFromHash, inboxView, type FactoryWorkItem, type InboxAsk, type InboxRoute } from "./inbox";

const ticket = (number: number, status: WorkItemStatus, patch: Partial<WorkItem> = {}): WorkItem => ({
  id: `t${number}`, number, ref: `C-${number}`, links: [], title: `Ticket ${number}`, repo: "o/r", route: [], currentStation: "build", currentTitle: "Build", status, since: 0, agents: [], pullRequests: [], subIssues: [], stations: {}, ...patch,
});

const of = (factory: string, ...workItems: WorkItem[]): FactoryWorkItem[] => workItems.map((t) => ({ factory, workItem: t }));
const core = (...workItems: WorkItem[]) => of("core", ...workItems);

describe("inboxItems", () => {
  it("Given tickets of every status When the items are derived Then only needs-input and failed tickets remain", () => {
    // Given
    const tickets = core(ticket(1, "needs-input"), ticket(2, "failed"), ticket(3, "running"), ticket(4, "idle"), ticket(5, "done"));

    // When
    const items = inboxItems(tickets);

    // Then
    expect(items.map((i) => i.workItem.number!).sort((a, b) => a - b)).toEqual([1, 2]);
  });

  it("Given a closed ticket whose station is failed When the items are derived Then it is not listed", () => {
    // Given
    const tickets = core(ticket(8, "closed", { closedReason: "not_planned", stations: { build: { state: "failed" } }, failReason: "check failed" }));

    // When
    const items = inboxItems(tickets);

    // Then
    expect(items).toEqual([]);
  });

  it("Given a held ticket without a reason When the items are derived Then it is not listed", () => {
    // Given
    const tickets = core(ticket(8, "held"));

    // When
    const items = inboxItems(tickets);

    // Then
    expect(items).toEqual([]);
  });

  it.each<[string, WorkItem, string]>([
    ["a reply", ticket(7, "needs-input", { title: "Prorate", waitingOn: "person" }), "Build · Waiting for your reply"],
    ["a merge", ticket(7, "needs-input", { title: "Prorate", currentStation: "merge", currentTitle: "Merge", waitingOn: "github", waitingFor: "pr_merged", waitingPr: 41 }), "Merge · Waiting for you to merge PR #41"],
    ["an approval", ticket(7, "needs-input", { title: "Prorate", currentStation: "review", currentTitle: "Review", waitingOn: "github", waitingFor: "person_approval", waitingPr: 41 }), "Review · Waiting for you to approve PR #41"],
    ["a failure", ticket(7, "failed", { title: "Prorate", failReason: "go test failed..." }), "Build · go test failed"],
    ["a blocked work item", ticket(7, "held", { title: "Prorate", heldReason: "acme/api#10 (closed as not planned)" }), "Build · acme/api#10 (closed as not planned)"],
    ["a sign-in", ticket(7, "needs-input", { title: "Prorate", waitingOn: "sign_in", waitingServer: "sentry" }), "Build · Waiting for a sign-in to MCP server sentry: run schematicx mcp connect sentry"],
  ])("Given %s When the item is derived Then the second line names the station and the reason, not the title", (_, workItem, expected) => {
    // Given
    const tickets = core(workItem);

    // When
    const [item] = inboxItems(tickets);

    // Then
    expect(item?.line).toBe(expected);
    expect(item?.line).not.toContain("Prorate");
  });

  it("Given a work item held for a sign-in When the item is derived Then it is listed under Blocked, not as a question", () => {
    // Given
    const tickets = core(ticket(7, "needs-input", { waitingOn: "sign_in", waitingServer: "sentry" }));

    // When
    const [item] = inboxItems(tickets);

    // Then
    expect(item?.ask).toBe("blocked");
  });

  it("Given a merge wait at Merge on a work item with no PR yet When the item is derived Then the line says it waits for a PR", () => {
    // Given
    const tickets = core(ticket(7, "needs-input", { currentStation: "merge", currentTitle: "Merge", waitingOn: "github", waitingFor: "pr_merged" }));

    // When
    const [item] = inboxItems(tickets);

    // Then
    expect(item?.line).toBe("Merge · Waiting for a PR");
  });

  it("Given a merge wait on a work item with no PR yet When searching for waiting for a PR Then it is found", () => {
    // Given
    const tickets = core(
      ticket(7, "needs-input", { currentStation: "merge", currentTitle: "Merge", waitingOn: "github", waitingFor: "pr_merged" }),
      ticket(3, "needs-input", { waitingOn: "person" }),
    );

    // When
    const items = inboxItems(tickets, "waiting for a pr");

    // Then
    expect(items.map((i) => i.workItem.number)).toEqual([7]);
  });

  it("Given a failed ticket whose second Review agent stopped When the item is derived Then the line names Review (2)", () => {
    // Given
    const tickets = core(ticket(7, "failed", {
      currentStation: "review",
      currentTitle: "Review",
      failReason: "Lint failed",
      stations: { review: { state: "failed", session: "r2" } },
      agents: [
        { station: "review", number: 1, session: "r1", state: "done", startedAt: 1 },
        { station: "review", number: 2, session: "r2", state: "failed", startedAt: 3 },
      ],
    }));

    // When
    const [item] = inboxItems(tickets);

    // Then
    expect(item?.line).toBe("Review (2) · Lint failed");
  });

  describe("a question from a spawned agent", () => {
    const stations: StationInfo[] = [
      { name: "build", title: "Build", agent: true },
      { name: "ux_probe", title: "UX probe", agent: true },
    ];
    const asking = (buildState: StationState) => ticket(7, "needs-input", {
      title: "Prorate",
      waitingOn: "person",
      route: ["build", "ux_probe"],
      waitingOnSpawns: buildState === "running" ? ["ux_probe"] : [],
      stations: { build: { state: buildState, session: "b1" }, ux_probe: { state: "waiting", session: "p1" } },
      agents: [
        { station: "build", number: 1, session: "b1", state: buildState, startedAt: 1 },
        { station: "ux_probe", number: 1, session: "p1", state: "waiting", startedAt: 2 },
      ],
    });

    it("Given Build parked on its spawns while the UX probe it spawned asks When the item is derived Then the line names the UX probe as the one waiting for a reply", () => {
      // Given
      const tickets = [{ factory: "core", workItem: asking("running"), stations }];

      // When
      const [item] = inboxItems(tickets);

      // Then
      expect(item?.line).toBe("UX probe · Waiting for your reply");
    });

    it("Given Build itself waits for an answer When the item is derived Then the line names Build", () => {
      // Given
      const tickets = [{ factory: "core", workItem: asking("waiting"), stations }];

      // When
      const [item] = inboxItems(tickets);

      // Then
      expect(item?.line).toBe("Build · Waiting for your reply");
    });

    it("Given the UX probe it spawned asks while the work item keeps a wait on its PR's merge When viewed Then it is under Answer", () => {
      // Given
      const items = inboxItems([{ factory: "core", workItem: { ...asking("running"), waitingFor: "pr_merged", waitingPr: 41 }, stations }]);

      // When
      const view = inboxView(items, { ...INBOX_START, ask: "question" }, ["core"]);

      // Then
      expect(view.shown.map((i) => i.line)).toEqual(["UX probe · Waiting for your reply"]);
    });

    it("Given the UX probe it spawned asks When searching for the probe's name Then the work item is found", () => {
      // Given
      const tickets = [{ factory: "core", workItem: asking("running"), stations }, ...core(ticket(3, "needs-input", { title: "Invoice" }))];

      // When
      const items = inboxItems(tickets, "ux probe");

      // Then
      expect(items.map((i) => i.workItem.number)).toEqual([7]);
    });
  });

  it("Given a held reason with a control character When the line is built Then it is cleaned", () => {
    // Given
    const tickets = core(ticket(7, "held", { heldReason: "acme/api#10\u202eclosed" }));

    // When
    const [item] = inboxItems(tickets);

    // Then
    expect(item?.line).toBe("Build · acme/api#10 closed");
  });

  it.each([
    ["#12", [12]],
    ["12", [12]],
    ["prorate", [12]],
    ["tests broke", [12]],
    ["waiting for your reply", [3]],
    ["stopped at", []],
    ["is waiting for your answer", []],
    ["not planned", [8]],
    ["PRORATE", [12]],
    ["zzz", []],
  ])("Given a failed, a questioning and a blocked ticket When filtering by %s Then the matching numbers are %j", (query, expected) => {
    // Given
    const tickets = core(
      ticket(12, "failed", { title: "Prorate", failReason: "Tests broke" }),
      ticket(3, "needs-input", { title: "Invoice" }),
      ticket(8, "held", { title: "Refund", heldReason: "acme/api#10 (closed as not planned)" }),
    );

    // When
    const items = inboxItems(tickets, query);

    // Then
    expect(items.map((i) => i.workItem.number)).toEqual(expected);
  });

  it("Given waits that began at different times and one tie When derived Then newest since first, higher number first on a tie", () => {
    // Given
    const tickets = core(
      ticket(1, "failed", { since: 100 }),
      ticket(2, "needs-input", { since: 300 }),
      ticket(3, "failed", { since: 200 }),
      ticket(9, "needs-input", { since: 200 }),
    );

    // When
    const items = inboxItems(tickets);

    // Then
    expect(items.map((i) => i.workItem.number)).toEqual([2, 9, 3, 1]);
  });

  const issueless = (n: number, since: number) => ticket(n, "failed", { id: `w${n}`, number: undefined, since });

  it.each([
    ["C-39 without an issue among C-38 and C-40", [ticket(38, "failed", { since: 200 }), issueless(39, 200), ticket(40, "failed", { since: 200 })], ["C-40", "C-39", "C-38"]],
    ["C-39 and C-135, both without an issue", [issueless(39, 200), issueless(135, 200)], ["C-135", "C-39"]],
  ])("Given waits with the same since, %s, When derived Then they are in numeric ref order, highest first", (_, workItems, expected) => {
    // Given
    const tickets = core(...workItems);

    // When
    const items = inboxItems(tickets);

    // Then
    expect(items.map((i) => i.workItem.ref)).toEqual(expected);
  });

  it("Given C-39 without an issue waiting since later than C-135 When derived Then since decides before the ref", () => {
    // Given
    const tickets = core(issueless(135, 100), issueless(39, 300));

    // When
    const items = inboxItems(tickets);

    // Then
    expect(items.map((i) => i.workItem.ref)).toEqual(["C-39", "C-135"]);
  });

  it("Given waiting tickets of two factories When derived Then they are sorted together and each item carries its factory", () => {
    // Given
    const tickets = [
      ...of("core", ticket(1, "needs-input", { since: 100 }), ticket(2, "failed", { since: 300 })),
      ...of("bugs", ticket(57, "needs-input", { since: 200 })),
    ];

    // When
    const items = inboxItems(tickets);

    // Then
    expect(items.map((i) => [i.factory, i.workItem.number])).toEqual([["core", 2], ["bugs", 57], ["core", 1]]);
  });

  it("Given waiting tickets of two factories When filtering by a term Then only matches of either factory remain", () => {
    // Given
    const tickets = [
      ...of("core", ticket(1, "needs-input", { title: "Prorate" }), ticket(2, "needs-input", { title: "Invoice" })),
      ...of("bugs", ticket(57, "failed", { title: "Prorate crash" })),
    ];

    // When
    const items = inboxItems(tickets, "prorate");

    // Then
    expect(items.toSorted((a, b) => a.factory.localeCompare(b.factory)).map((i) => [i.factory, i.workItem.number])).toEqual([["bugs", 57], ["core", 1]]);
  });

  it.each([
    ["#", ["t12"]],
    ["undefined", []],
    ["tidy", ["w1"]],
  ])("Given a waiting work item without an issue and #12 When filtering by %s Then the matching ids are %j", (query, expected) => {
    // Given
    const tickets = core(ticket(12, "failed", { title: "Prorate" }), ticket(0, "needs-input", { id: "w1", number: undefined, title: "Tidy the copy" }));

    // When
    const items = inboxItems(tickets, query);

    // Then
    expect(items.map((i) => i.workItem.id)).toEqual(expected);
  });

  it.each([
    ["the numbered one first", (numbered: WorkItem, issueless: WorkItem) => [numbered, issueless]],
    ["the one without an issue first", (numbered: WorkItem, issueless: WorkItem) => [issueless, numbered]],
  ])("Given failed #12 and a failed work item without an issue with the same since, passed %s, When derived Then #12 comes first", (_, order) => {
    // Given
    const numbered = ticket(12, "failed", { title: "Prorate", currentTitle: "Build", failReason: "Tests broke", since: 200 });
    const issueless = ticket(0, "failed", { id: "w1", number: undefined, title: "Tidy the copy", currentTitle: "Review", failReason: "Lint failed", since: 200 });
    const tickets = core(...order(numbered, issueless));

    // When
    const items = inboxItems(tickets);

    // Then
    expect(items.map((i) => [i.workItem.id, i.line])).toEqual([
      ["t12", "Build · Tests broke"],
      ["w1", "Review · Lint failed"],
    ]);
  });

  it("Given two waiting work items without an issue with the same since When derived Then both are listed in input order", () => {
    // Given
    const tickets = core(
      ticket(0, "needs-input", { id: "w2", number: undefined, title: "Rename the tab", since: 200 }),
      ticket(0, "failed", { id: "w1", number: undefined, title: "Tidy the copy", currentTitle: "Build", failReason: "Lint failed", since: 200 }),
    );

    // When
    const items = inboxItems(tickets);

    // Then
    expect(items.map((i) => [i.workItem.id, i.line])).toEqual([
      ["w2", "Build · Waiting for your reply"],
      ["w1", "Build · Lint failed"],
    ]);
  });

  it("Given a failed work item without an issue When searching for a word of its title Then it is listed with its failure line", () => {
    // Given
    const tickets = core(
      ticket(0, "failed", { id: "w1", number: undefined, title: "Tidy the copy", currentTitle: "Build", failReason: "Lint failed" }),
      ticket(3, "needs-input", { title: "Invoice" }),
    );

    // When
    const items = inboxItems(tickets, "copy");

    // Then
    expect(items.map((i) => [i.workItem.id, i.line])).toEqual([["w1", "Build · Lint failed"]]);
  });

  it("Given a factory with no waiting tickets When derived Then it adds no rows", () => {
    // Given
    const tickets = [...of("core", ticket(1, "needs-input")), ...of("minimal", ticket(12, "running"), ticket(9, "done"))];

    // When
    const items = inboxItems(tickets);

    // Then
    expect(items.map((i) => i.factory)).toEqual(["core"]);
  });
});

describe("inboxView", () => {
  const reply = ticket(1, "needs-input", { waitingOn: "person" });
  const question = ticket(2, "needs-input", { waitingOn: "person", question: "Which plan?" });
  const replyWithPr = ticket(3, "needs-input", { pr: 41, waitingPr: 41, waitingOn: "github", waitingFor: "person_reply" });
  const merge = ticket(4, "needs-input", { pr: 42, waitingPr: 42, waitingOn: "github", waitingFor: "pr_merged" });
  const approval = ticket(5, "needs-input", { pr: 43, waitingPr: 43, waitingOn: "github", waitingFor: "person_approval" });
  const failed = ticket(6, "failed", { failReason: "tests broke" });
  const held = ticket(7, "held", { heldReason: "acme/api#10 is open" });
  const every = () => inboxItems(core(reply, question, replyWithPr, merge, approval, failed, held));

  it.each<[InboxAsk, number[]]>([
    ["question", [1, 2, 3]],
    ["merge", [4, 5]],
    ["failed", [6]],
    ["blocked", [7]],
  ])("Given a reply, a question, a reply on a pull request, a merge, an approval, a failure and a hold When Asks is %s Then only its work items are shown", (ask, numbers) => {
    // Given
    const items = every();

    // When
    const view = inboxView(items, { ...INBOX_START, ask }, ["core"]);

    // Then
    expect(view.shown.map((i) => i.workItem.number!).sort((a, b) => a - b)).toEqual(numbers);
  });

  it("Given a reply, a question, a reply on a pull request, a merge, an approval, a failure and a hold When viewed Then each ask is counted", () => {
    // Given
    const items = every();

    // When
    const view = inboxView(items, INBOX_START, ["core"]);

    // Then
    expect(view.asks.map((a) => [a.label, a.count])).toEqual([["Answer", 3], ["Merge", 2], ["Failed", 1], ["Blocked", 1]]);
  });

  it("Given a wait for the approvals on a PR When Asks is Merge Then it is shown", () => {
    // Given
    const items = inboxItems(core(reply, ticket(8, "needs-input", { pr: 44, waitingPr: 44, waitingOn: "github", waitingFor: "github_approvals" })));

    // When
    const view = inboxView(items, { ...INBOX_START, ask: "merge" }, ["core"]);

    // Then
    expect(view.shown.map((i) => i.workItem.number)).toEqual([8]);
  });

  it("Given merges and a failure on core and a merge on bugs When Floor is core Then All and each ask count only core's work items", () => {
    // Given
    const items = inboxItems([...core(merge, approval, failed), ...of("bugs", ticket(8, "needs-input", { pr: 50, waitingPr: 50, waitingOn: "github", waitingFor: "pr_merged" }))]);

    // When
    const view = inboxView(items, { ...INBOX_START, floor: "core" }, ["bugs", "core"]);

    // Then
    expect([view.onFloor, view.asks.map((a) => [a.label, a.count])]).toEqual([3, [["Merge", 2], ["Failed", 1]]]);
  });

  it("Given a failure on bugs only When Floor is bugs Then Answer is not offered", () => {
    // Given
    const items = inboxItems([...core(reply), ...of("bugs", ticket(8, "failed"))]);

    // When
    const view = inboxView(items, { ...INBOX_START, floor: "bugs" }, ["bugs", "core"]);

    // Then
    expect(view.asks.map((a) => a.key)).toEqual(["failed"]);
  });

  it("Given Asks Merge is picked When Floor bugs has no merges Then Merge stays offered with a count of 0", () => {
    // Given
    const items = inboxItems([...core(merge), ...of("bugs", ticket(8, "failed"))]);

    // When
    const view = inboxView(items, { ...INBOX_START, ask: "merge", floor: "bugs" }, ["bugs", "core"]);

    // Then
    expect(view.asks.map((a) => [a.key, a.count])).toEqual([["merge", 0], ["failed", 1]]);
  });

  it("Given no floors known yet When Floor core is picked Then the pick is kept and only core is shown", () => {
    // Given
    const items = inboxItems([...core(failed), ...of("bugs", ticket(8, "failed"))]);

    // When
    const view = inboxView(items, { ...INBOX_START, floor: "core" }, []);

    // Then
    expect([view.floor, view.shown.map((i) => i.factory)]).toEqual(["core", ["core"]]);
  });

  it("Given only failures and replies When viewed Then the asks offered are only Answer and Failed", () => {
    // Given
    const items = inboxItems(core(reply, failed));

    // When
    const view = inboxView(items, INBOX_START, ["core"]);

    // Then
    expect(view.asks.map((a) => a.key)).toEqual(["question", "failed"]);
  });

  it("Given failures on two floors When Asks is Failed and Floor is bugs Then only the bugs failure is shown", () => {
    // Given
    const items = inboxItems([...core(failed, reply), ...of("bugs", ticket(8, "failed"), ticket(9, "needs-input"))]);

    // When
    const view = inboxView(items, { ...INBOX_START, ask: "failed", floor: "bugs" }, ["bugs", "core"]);

    // Then
    expect(view.shown.map((i) => `${i.factory}/${i.workItem.number}`)).toEqual(["bugs/8"]);
  });

  it("Given work items of core only among three floors When viewed Then only core is offered as a floor", () => {
    // Given
    const items = inboxItems(core(failed));

    // When
    const view = inboxView(items, INBOX_START, ["bugs", "core", "minimal"]);

    // Then
    expect(view.floors).toEqual(["core"]);
  });

  it("Given a floor that is no known factory When viewed Then Floor falls back to All and every row is shown", () => {
    // Given
    const items = inboxItems(core(failed, reply));

    // When
    const view = inboxView(items, { ...INBOX_START, floor: "gone" }, ["core"]);

    // Then
    expect([view.floor, view.shown.length]).toEqual([null, 2]);
  });
});

describe("the Inbox route", () => {
  it.each<[string, InboxRoute]>([
    ["#inbox", INBOX_START],
    ["#inbox/q=snap%20guides/ask=merge/floor=full", { q: "snap guides", ask: "merge", floor: "full", menu: null }],
    ["#inbox/ask=blocked/ask-menu", { ...INBOX_START, ask: "blocked", menu: "ask" }],
    ["#inbox/floor=core/floor-menu", { ...INBOX_START, floor: "core", menu: "floor" }],
  ])("Given %s When it is read and written again Then the route is read and the same hash comes back", (hash, route) => {
    // When
    const read = inboxRouteFromHash(hash);

    // Then
    expect([read, read && inboxHash(read)]).toEqual([route, hash]);
  });

  it("Given an unknown ask When the hash is read Then Asks falls back to All", () => {
    // When
    const route = inboxRouteFromHash("#inbox/ask=snooze/q=x");

    // Then
    expect(route).toEqual({ ...INBOX_START, q: "x" });
  });

  it("Given the hash of another page When it is read Then there is no Inbox route", () => {
    // When
    const route = inboxRouteFromHash("#issues/q=x");

    // Then
    expect(route).toBeNull();
  });
});
