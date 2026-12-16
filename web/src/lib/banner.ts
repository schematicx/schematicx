import type { WorkItemDetail } from "../data/types";
import type { WorkItemDetailResponse } from "../types";
import { agentName, stationTitle } from "./agents";
import { clockText, elapsedText } from "./time";

/** What a work item's status card says, about its current agent, times in `timeZone` (default local). */
export function bannerOf(wire: WorkItemDetailResponse, timeZone?: string): WorkItemDetail["banner"] {
  const { run } = wire;
  const current = wire.agents.findLast((agent) => agent.station === wire.station);
  const station = current ? agentName(wire.agents, current) : stationTitle(wire.station);
  const elapsed = elapsedText(run.elapsedSeconds);
  switch (wire.status) {
    case "running": {
      const body = `Started at ${clockText(run.startedAt, timeZone)}, running for ${elapsed}. Open its chat to follow along.`;
      return { title: `${station} is running`, body };
    }
    case "needs-input":
      return { title: `${station} is waiting for you`, body: "Open its chat to answer." };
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
