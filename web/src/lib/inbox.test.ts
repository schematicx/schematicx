import { describe, expect, it } from "vitest";
import type { StationInfo, StationState, WorkItem, WorkItemStatus } from "../issueTypes";
import { inboxItems, type FactoryWorkItem } from "./inbox";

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

  it("Given a held ticket with a reason When the items are derived Then it is listed with a line naming the blocker", () => {
    // Given
    const tickets = core(ticket(8, "held", { title: "Prorate", heldReason: "acme/api#10 (closed as not planned)" }));

    // When
    const [item] = inboxItems(tickets);

    // Then
    expect(item?.line).toBe("Prorate is blocked: acme/api#10 (closed as not planned).");
  });

  it("Given a held ticket without a reason When the items are derived Then it is not listed", () => {
    // Given
    const tickets = core(ticket(8, "held"));

    // When
    const items = inboxItems(tickets);

    // Then
    expect(items).toEqual([]);
  });

  it("Given a failed ticket stopped at Build When the item is derived Then the line names the station", () => {
    // Given
    const tickets = core(ticket(7, "failed", { title: "Prorate", currentTitle: "Build" }));

    // When
    const [item] = inboxItems(tickets);

    // Then
    expect(item?.line).toBe("Prorate stopped at Build.");
  });

  it("Given a failed ticket whose second Review agent stopped When the item is derived Then the line names Review (2)", () => {
    // Given
    const tickets = core(ticket(7, "failed", {
      title: "Prorate",
      currentStation: "review",
      currentTitle: "Review",
      stations: { review: { state: "failed", session: "r2" } },
      agents: [
        { station: "review", number: 1, session: "r1", state: "done", startedAt: 1 },
        { station: "review", number: 2, session: "r2", state: "failed", startedAt: 3 },
      ],
    }));

    // When
    const [item] = inboxItems(tickets);

    // Then
    expect(item?.line).toBe("Prorate stopped at Review (2).");
  });

  it.each(["person", "github"] as const)("Given a needs-input ticket waiting on %s When the item is derived Then the line says it waits for an answer", (waitingOn) => {
    // Given
    const tickets = core(ticket(7, "needs-input", { title: "Prorate", waitingOn }));

    // When
    const [item] = inboxItems(tickets);

    // Then
    expect(item?.line).toBe("Prorate is waiting for your answer.");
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
      stations: { build: { state: buildState, session: "b1" }, ux_probe: { state: "waiting", session: "p1" } },
      agents: [
        { station: "build", number: 1, session: "b1", state: buildState, startedAt: 1 },
        { station: "ux_probe", number: 1, session: "p1", state: "waiting", startedAt: 2 },
      ],
    });

    it("Given Build parked on its spawns while the UX probe it spawned asks When the item is derived Then the line names the UX probe by its station title", () => {
      // Given
      const tickets = [{ factory: "core", workItem: asking("running"), stations }];

      // When
      const [item] = inboxItems(tickets);

      // Then
      expect(item?.line).toBe("Prorate is waiting for your answer to UX probe.");
    });

    it("Given Build itself waits for an answer When the item is derived Then the line names no station", () => {
      // Given
      const tickets = [{ factory: "core", workItem: asking("waiting"), stations }];

      // When
      const [item] = inboxItems(tickets);

      // Then
      expect(item?.line).toBe("Prorate is waiting for your answer.");
    });
  });

  it("Given a title with a control character When the line is built Then it is cleaned", () => {
    // Given
    const tickets = core(ticket(7, "needs-input", { title: "Pro‮rate" }));

    // When
    const [item] = inboxItems(tickets);

    // Then
    expect(item?.line).toBe("Pro rate is waiting for your answer.");
  });

  it.each([
    ["#12", [12]],
    ["12", [12]],
    ["prorate", [12]],
    ["stopped at", [12]],
    ["waiting for your", [3]],
    ["PRORATE", [12]],
    ["zzz", []],
  ])("Given two waiting tickets When filtering by %s Then the matching numbers are %j", (query, expected) => {
    // Given
    const tickets = core(ticket(12, "failed", { title: "Prorate", currentTitle: "Build" }), ticket(3, "needs-input", { title: "Invoice" }));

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

  it("Given a waiting work item without an issue When derived Then it is listed with a line naming its title", () => {
    // Given
    const tickets = core(ticket(0, "needs-input", { id: "w1", number: undefined, title: "Tidy the copy" }));

    // When
    const [item] = inboxItems(tickets);

    // Then
    expect(item?.line).toBe("Tidy the copy is waiting for your answer.");
  });

  it.each([
    ["the numbered one first", (numbered: WorkItem, issueless: WorkItem) => [numbered, issueless]],
    ["the one without an issue first", (numbered: WorkItem, issueless: WorkItem) => [issueless, numbered]],
  ])("Given failed #12 and a failed work item without an issue with the same since, passed %s, When derived Then #12 comes first", (_, order) => {
    // Given
    const numbered = ticket(12, "failed", { title: "Prorate", currentTitle: "Build", since: 200 });
    const issueless = ticket(0, "failed", { id: "w1", number: undefined, title: "Tidy the copy", currentTitle: "Review", since: 200 });
    const tickets = core(...order(numbered, issueless));

    // When
    const items = inboxItems(tickets);

    // Then
    expect(items.map((i) => [i.workItem.id, i.line])).toEqual([
      ["t12", "Prorate stopped at Build."],
      ["w1", "Tidy the copy stopped at Review."],
    ]);
  });

  it("Given two waiting work items without an issue with the same since When derived Then both are listed in input order", () => {
    // Given
    const tickets = core(
      ticket(0, "needs-input", { id: "w2", number: undefined, title: "Rename the tab", since: 200 }),
      ticket(0, "failed", { id: "w1", number: undefined, title: "Tidy the copy", currentTitle: "Build", since: 200 }),
    );

    // When
    const items = inboxItems(tickets);

    // Then
    expect(items.map((i) => [i.workItem.id, i.line])).toEqual([
      ["w2", "Rename the tab is waiting for your answer."],
      ["w1", "Tidy the copy stopped at Build."],
    ]);
  });

  it("Given a failed work item without an issue When searching for a word of its title Then it is listed with its stopped line", () => {
    // Given
    const tickets = core(
      ticket(0, "failed", { id: "w1", number: undefined, title: "Tidy the copy", currentTitle: "Build" }),
      ticket(3, "needs-input", { title: "Invoice" }),
    );

    // When
    const items = inboxItems(tickets, "copy");

    // Then
    expect(items.map((i) => [i.workItem.id, i.line])).toEqual([["w1", "Tidy the copy stopped at Build."]]);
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
