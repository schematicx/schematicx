import { describe, expect, it } from "vitest";
import { overviewBanner } from "./banner";
import type { AgentView, StationInfo, StationState, StationView, WorkItem } from "../issueTypes";

const AT = new Date(2026, 10, 2, 14, 5).getTime();
const view = (state: StationState): StationView => ({ state, session: "s", runs: 1, startedAt: AT });
const merge: AgentView = { station: "merge", number: 1, session: "merge-1", state: "done", startedAt: AT };
const review = (number: number, state: StationState, title: string): AgentView => ({
  station: "review", number, session: `review-${number}`, state, startedAt: AT + number, parent: { station: "merge", number: 1 }, title,
});
const STATIONS: StationInfo[] = [
  { name: "build", title: "Build", agent: true },
  { name: "review", title: "Review", agent: true, role: "review" },
  { name: "merge", title: "Merge", agent: true, role: "merge", waitsFor: "pr_settled" },
];

/** Merge held while the checks on PR #41 run, with its spawned Review agents and the one Go names as asking. */
function held(agents: AgentView[], asking?: number): WorkItem {
  return {
    id: "a", number: 7, ref: "C-7", links: [], title: "T", repo: "acme/api", route: ["build", "review", "merge"], currentStation: "merge", currentTitle: "Merge",
    status: asking === undefined ? "idle" : "needs-input", since: AT, waitingOn: "github", waitingFor: "pr_settled", waitingPr: 41,
    stations: { review: view(agents.length > 0 ? "waiting" : "done"), merge: view("waiting") },
    agents: [merge, ...agents], pullRequests: [], subIssues: [],
    ...(asking !== undefined && { askingStation: "review", askingAgent: asking }),
  };
}

describe("the status banner while merge is held for the PR's checks", () => {
  it("Given no agent asking When choosing Then it says GitHub runs the checks and asks nothing", () => {
    // Given
    const t = held([]);

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({
      tone: "run",
      title: "Merge is waiting for GitHub",
      body: "The checks on PR #41 are still running. Merge runs again once they finish; nothing is needed from you.",
      primary: { kind: "pr", label: "Open PR #41" },
    });
  });

  it("Given a spawned Review asking When choosing Then its question comes first", () => {
    // Given
    const t = held([review(1, "waiting", "Round 1")], 1);

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({
      tone: "need",
      title: "Review · Round 1 is waiting for you",
      body: "Review · Round 1 is waiting for your reply. Open its chat to answer.",
      primary: { kind: "open", label: "Open Review · Round 1", station: "review", agent: 1 },
    });
  });

  it("Given the first spawned Review asking and the second running When choosing Then it opens the first", () => {
    // Given
    const t = held([review(1, "waiting", "Round 1"), review(2, "running", "Round 2")], 1);

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner.primary).toMatchObject({ kind: "open", station: "review", agent: 1 });
  });

  it("Given the first spawned Review asking and the second waiting on its own spawns When choosing Then it opens the first", () => {
    // Given
    const t = held([review(1, "waiting", "Round 1"), review(2, "waiting", "Round 2")], 1);

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner.primary).toMatchObject({ kind: "open", station: "review", agent: 1 });
  });

  it("Given a spawned Review waiting only on its own spawns When choosing Then it says GitHub runs the checks", () => {
    // Given
    const t = held([review(1, "waiting", "Round 1")]);

    // When
    const banner = overviewBanner(t, STATIONS);

    // Then
    expect(banner).toMatchObject({ tone: "run", title: "Merge is waiting for GitHub" });
  });
});
