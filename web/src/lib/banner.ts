import type { GithubWait, WorkItemDetail } from "../data/types";
import type { WorkItemDetailResponse } from "../types";
import type { AgentState, StationInfo, StationState, WorkItem } from "../issueTypes";
import { agentName, ownAgentName, stationAgents, stationTitle, workItemAgent, workItemAgentLabel } from "./agents";
import { heldText } from "./blockedBy";
import { closedLine, signInWaitText } from "./issues";
import { cleanText, clockTime, pullUrl } from "./text";
import { clockText, elapsedText } from "./time";

const GITHUB_WAIT_TITLES: Record<GithubWait, string> = {
  pr_merged: "Waiting for you to merge PR",
  person_approval: "Waiting for you to approve PR",
  person_reply: "Waiting for you to answer on PR",
  pr_settled: "Waiting for GitHub to finish the checks on PR",
  github_approvals: "Waiting for the approvals on PR",
};

const SIGN_IN_BODY = "Run the command in a terminal on the engine's machine; the work item goes on by itself once signed in.";

/** What a work item held on GitHub waits for, naming its PR: `Waiting for you to approve PR #12`. */
export function githubWaitTitle(waitingFor: GithubWait, pr: number): string {
  return `${GITHUB_WAIT_TITLES[waitingFor]} #${pr}`;
}

function githubWaitBanner(wire: WorkItemDetailResponse): WorkItemDetail["banner"] | undefined {
  if (wire.waitingOn !== "github" || !wire.waitingFor || wire.waitingFor === "mcp_sign_in") return undefined;
  const number = wire.waitingPr ?? wire.pr?.number;
  if (number === undefined) {
    return { title: "Waiting for a PR", body: "This work item has no PR yet, so what it waits for cannot happen." };
  }
  const banner: WorkItemDetail["banner"] = {
    title: githubWaitTitle(wire.waitingFor, number),
    body: "It goes on by itself once GitHub shows it.",
  };
  if (wire.pr) banner.link = { text: `Open PR #${wire.pr.number}`, url: wire.pr.url };
  return banner;
}

/** What a work item's status card says, about its current agent, times in `timeZone` (default local). */
export function bannerOf(wire: WorkItemDetailResponse, timeZone?: string): WorkItemDetail["banner"] {
  const { run } = wire;
  const current = wire.agents.findLast((agent) => !agent.parent && agent.station === wire.station);
  const station = current ? agentName(wire.agents, current) : stationTitle(wire.station);
  if (wire.waitingOnSpawns > 0) {
    const agents = wire.waitingOnSpawns === 1 ? "1 agent" : `${wire.waitingOnSpawns} agents`;
    return { title: `${station} is waiting on ${agents}`, body: "It goes on once they have finished. Open their chats to follow along." };
  }
  const elapsed = elapsedText(run.elapsedSeconds);
  switch (wire.status) {
    case "running": {
      const body = `Started at ${clockText(run.startedAt, timeZone)}, running for ${elapsed}. Open its chat to follow along.`;
      return { title: `${station} is running`, body };
    }
    case "needs-input":
      if (wire.waitingOn === "sign_in" && wire.waitingServer !== undefined) {
        return { title: signInWaitText(wire.waitingServer), body: SIGN_IN_BODY };
      }
      return githubWaitBanner(wire) ?? { title: `${station} is waiting for you`, body: "Open its chat to answer." };
    case "failed":
      return { title: `${station} failed`, body: run.failureReason ?? "" };
    case "done": {
      const ended = run.endedAt ? clockText(run.endedAt, timeZone) : "";
      return {
        title: `${station} finished`,
        body: `Done at ${ended} after ${elapsed}. Its summary is the last message in its chat.`,
      };
    }
  }
}

type BannerTone = "need" | "fail" | "run" | "idle";

/**
 * `agent` is the number of the station's agent the action is for, absent when the station has none. `message` opens
 * that agent's chat with its reply box focused.
 */
export type BannerAction =
  | { kind: "pr"; label: string; url: string }
  | { kind: "open"; label: string; station: string; agent?: number }
  | { kind: "message"; label: string; station: string; agent?: number }
  | { kind: "retry"; label: string; station: string; agent?: number };

export interface Banner {
  tone: BannerTone;
  title: string;
  body: string;
  primary?: BannerAction;
  secondary?: BannerAction;
}

const SPEC_PR_WAITS = new Set(["spec_pr_merged", "spec_pr_approved"]);
// The waits where Review has approved the PR and the person's step on GitHub lets the merge go on; the old client
// gave such a station the merge role.
const APPROVAL_WAITS: ReadonlySet<string> = new Set(["person_approval"]);
const ENDED: ReadonlySet<AgentState> = new Set(["done", "failed"]);

// The work item's own current station wins, else the first in route order.
function stationIn(workItem: WorkItem, state: StationState): string | undefined {
  if (workItem.stations[workItem.currentStation]?.state === state) return workItem.currentStation;
  return workItem.route.find((name) => workItem.stations[name]?.state === state);
}

function withoutTrailingDots(text: string): string {
  let end = text.length;
  while (end > 0 && text[end - 1] === ".") end--;
  return text.slice(0, end);
}

function banner(tone: BannerTone, title: string, body: string, ...actions: (BannerAction | null)[]): Banner {
  const [primary, secondary] = actions.filter((action) => action !== null);
  return { tone, title, body, ...(primary && { primary }), ...(secondary && { secondary }) };
}

// A banner whose one button only opens a chat: the design draws it quiet, not as the call to action.
function quiet(tone: BannerTone, title: string, body: string, action: BannerAction | null): Banner {
  return { tone, title, body, ...(action && { secondary: action }) };
}

/** What the Overview's status banner says for a work item: the first of eleven rules that matches. */
export function overviewBanner(workItem: WorkItem, stations: StationInfo[]): Banner {
  const name = (station: string) => cleanText(stations.find((s) => s.name === station)?.title ?? station);
  const withRole = (role: StationInfo["role"]) => stations.find((s) => s.role === role)?.name;
  const newest = (station: string) => workItemAgent(workItem, station, null);
  const newestName = (station: string) => {
    const agent = newest(station);
    return agent === undefined ? name(station) : ownAgentName(workItem, station, name(station), agent.number);
  };
  const agentOf = (station: string): { agent?: number } => {
    const agent = newest(station);
    return agent === undefined ? {} : { agent: agent.number };
  };
  // A station without a chat has nothing to open.
  const open = (station: string | undefined): BannerAction | null =>
    station === undefined || workItem.stations[station]?.session === undefined ? null : { kind: "open", label: `Open ${name(station)}`, station, ...agentOf(station) };
  const pr = (number: number | undefined): BannerAction | null => {
    const url = number === undefined ? null : pullUrl(workItem.repo, number);
    return number === undefined || url === null ? null : { kind: "pr", label: `Open PR #${number}`, url };
  };
  const waiting = stationIn(workItem, "waiting");
  // Retry looks only at the work item's main line, so a failed spawn under a running spawner offers none.
  const failed = workItem.status === "failed" ? stationIn(workItem, "failed") : undefined;
  const running = stationIn(workItem, "running");

  if (workItem.status === "closed") {
    return quiet("idle", closedLine(workItem), "The factory stopped work on it. Reopen the issue on GitHub to bring the work item back.", open(workItem.open));
  }
  if (workItem.waitingOn === "sign_in" && workItem.waitingServer !== undefined) {
    return banner("need", signInWaitText(cleanText(workItem.waitingServer)), SIGN_IN_BODY, open(workItem.open));
  }
  const waitingInfo = stations.find((s) => s.name === waiting);
  if (waitingInfo !== undefined && workItem.waitingOn === "github" && ((waitingInfo.waitsFor !== undefined && SPEC_PR_WAITS.has(waitingInfo.waitsFor)) || waitingInfo.role === "spec")) {
    const number = workItem.waitingPr;
    const spec = withRole("spec") ?? waitingInfo.name;
    const body = waitingInfo.waitsFor === "spec_pr_approved"
      ? "The spec is written. Review and approve it on GitHub; the factory merges it after your approval."
      : "The spec is written. Review and merge it on GitHub; the factory never merges spec PRs.";
    return banner("need", number === undefined ? `${name(spec)} PR needs your review` : `${name(spec)} PR #${number} needs your review`, body, pr(number), open(spec));
  }
  if (waitingInfo !== undefined && workItem.waitingOn === "github" && waitingInfo.waitsFor === "person_reply") {
    const number = workItem.waitingPr;
    const s = newestName(waitingInfo.name);
    return banner("need", `${s} is waiting for you`, `Reply in a review thread on ${number === undefined ? "the PR" : `PR #${number}`} on GitHub, and ${s} goes on.`, pr(number), open(waitingInfo.name));
  }
  if (waitingInfo !== undefined && workItem.waitingOn === "github" && waitingInfo.waitsFor === "pr_merged") {
    const number = workItem.waitingPr;
    const s = newestName(waitingInfo.name);
    return banner("need", `${s} is waiting for you`, `${s} is done. Merge ${number === undefined ? "the PR" : `PR #${number}`} on GitHub, and the work item moves on.`, pr(number), open(waitingInfo.name));
  }
  if (waitingInfo !== undefined && waitingInfo.waitsFor === "pr_settled") {
    // A spawned agent's question during the hold is the one thing a person must act on; one waiting on its own spawns
    // asks nothing, so only the agent Go names as asking counts.
    const asking = workItem.agents.find((agent) => agent.parent !== undefined && agent.station === workItem.askingStation && agent.number === workItem.askingAgent);
    if (asking !== undefined) {
      const s = workItemAgentLabel(workItem, asking, name);
      const chat: BannerAction | null = workItem.stations[asking.station]?.session === undefined ? null : { kind: "open", label: `Open ${s}`, station: asking.station, agent: asking.number };
      return banner("need", `${s} is waiting for you`, `${s} is waiting for your reply. Open its chat to answer.`, chat);
    }
    const number = workItem.waitingPr;
    const s = newestName(waitingInfo.name);
    return banner("run", `${s} is waiting for GitHub`, `The checks on ${number === undefined ? "the PR" : `PR #${number}`} are still running. ${s} runs again once they finish; nothing is needed from you.`, pr(number), open(waitingInfo.name));
  }
  if (waitingInfo !== undefined && workItem.waitingOn === "github" && workItem.reviewerSilent !== undefined && (waitingInfo.waitsFor === "person_approval" || waitingInfo.waitsFor === "github_approvals")) {
    const number = workItem.waitingPr;
    const which = number === undefined ? "the PR" : `PR #${number}`;
    return banner("need", `Waiting for you: ${cleanText(workItem.reviewerSilent)} did not review ${which}`, "The factory stopped asking for a review after its tries. You decide how the work item goes on.", pr(number), open(waitingInfo.name));
  }
  if (waitingInfo !== undefined && workItem.waitingOn === "github" && waitingInfo.waitsFor === "github_approvals") {
    const number = workItem.waitingPr;
    const s = newestName(waitingInfo.name);
    return banner("need", `${s} is waiting for approvals`, `${s}'s exit needs approvals on ${number === undefined ? "the PR" : `PR #${number}`} that are not given yet. ${s} runs again once they are, or once a reviewer requests changes.`, pr(number), open(waitingInfo.name));
  }
  if (waitingInfo !== undefined && ((waitingInfo.waitsFor !== undefined && APPROVAL_WAITS.has(waitingInfo.waitsFor)) || waitingInfo.role === "merge")) {
    const number = workItem.waitingPr;
    const which = number === undefined ? "the PR" : `PR #${number}`;
    const merge = withRole("merge") ?? waitingInfo.name;
    return banner("need", `${name(merge)} is waiting for you`, `Review approved ${which}. Approve it on GitHub and ${name(merge)} will run.`, pr(number), open(merge));
  }
  if (workItem.heldReason !== undefined) {
    return banner("need", "Held by a blocker", `${cleanText(workItem.heldReason)}. Remove the dependency on GitHub to release it.`);
  }
  const held = heldText(workItem);
  if (held !== null) {
    return banner("idle", held, "Held until its blockers are done. The factory starts it then.");
  }
  const spawnsOut = workItem.waitingOnSpawns ?? [];
  // A spawn asking a person leaves a waiting station view, so the person rule below takes over.
  if (spawnsOut.length > 0 && waiting === undefined && workItem.stations[workItem.currentStation]?.state === "running") {
    const station = workItem.currentStation;
    const lead = stationAgents(workItem, station).filter((agent) => agent.parent === undefined).at(-1);
    const s = lead === undefined ? name(station) : ownAgentName(workItem, station, name(station), lead.number);
    const spawns = lead === undefined ? [] : workItem.agents.filter((agent) => agent.parent?.station === station && agent.parent.number === lead.number);
    const pending = spawns.filter((agent) => !ENDED.has(agent.state));
    const names = pending.length > 0 ? pending.map((agent) => workItemAgentLabel(workItem, agent, name)) : spawnsOut.map(name);
    const back = spawns.length - pending.length;
    const count = spawnsOut.length;
    const ref = lead === undefined ? {} : { agent: lead.number };
    return banner(
      "run",
      `${s} is waiting on ${count} ${count === 1 ? "agent" : "agents"}`,
      `Waiting on ${names.join(", ")}${back > 0 ? ` (${back} back already)` : ""}. ${s} keeps its memory and continues when they return. You can message it meanwhile.`,
      { kind: "message", label: `Message ${s}`, station, ...ref },
      { kind: "open", label: `Open ${s}`, station, ...ref },
    );
  }
  if (waiting !== undefined) {
    const s = newestName(waiting);
    return banner("need", `${s} is waiting for you`, `${s} is waiting for your reply. Open its chat to answer.`, open(waiting));
  }
  if (failed !== undefined) {
    const s = newestName(failed);
    const time = workItem.failedAt === undefined ? "" : clockTime(workItem.failedAt);
    const reason = withoutTrailingDots(cleanText(workItem.failReason ?? ""));
    const retry: BannerAction = { kind: "retry", label: `Retry ${s}`, station: failed, ...agentOf(failed) };
    return banner("fail", `${s} stopped`, `${s} stopped${time ? ` at ${time}` : ""}${reason ? `: ${reason}` : ""}. Retry it, or open its chat to tell it how to continue.`, retry, open(failed));
  }
  if (workItem.status === "done") {
    const noMerge = workItem.pr === undefined && stations.length > 0 && withRole("merge") === undefined;
    const merged = noMerge ? "Finished." : workItem.pr === undefined ? "Merged into main." : `Merged PR #${workItem.pr} into main.`;
    // Go's stations have no roles, so its done work item opens the station that ran last, where it merged.
    return quiet("idle", "Done", `${merged} Every station stays open for questions.`, open(withRole("merge") ?? workItem.open));
  }
  if (running !== undefined) {
    const started = workItem.stations[running]?.startedAt;
    const time = started === undefined ? "" : clockTime(started);
    return quiet("run", `${newestName(running)} is running`, `${time ? `Started at ${time}. ` : ""}Open its chat to follow along or add context.`, open(running));
  }
  return banner("idle", "Between stations", "Nothing is running right now. The next station starts shortly.");
}
