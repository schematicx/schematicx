import type { GithubWait, WorkItemDetail } from "../data/types";
import type { WorkItemDetailResponse } from "../types";
import { agentName, stationTitle } from "./agents";
import { clockText, elapsedText } from "./time";

const GITHUB_WAIT_TITLES: Record<GithubWait, string> = {
  pr_merged: "Waiting for you to merge PR",
  person_approval: "Waiting for you to approve PR",
  person_reply: "Waiting for you to answer on PR",
};

/** What a work item held on GitHub waits for, naming its PR: `Waiting for you to approve PR #12`. */
export function githubWaitTitle(waitingFor: GithubWait, pr: number): string {
  return `${GITHUB_WAIT_TITLES[waitingFor]} #${pr}`;
}

function githubWaitBanner(wire: WorkItemDetailResponse): WorkItemDetail["banner"] | undefined {
  if (wire.waitingOn !== "github" || !wire.waitingFor) return undefined;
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
