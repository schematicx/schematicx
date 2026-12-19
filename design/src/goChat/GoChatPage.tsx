import { Breadcrumb } from "../components/Breadcrumb";
import { AgentChat } from "./AgentChat";
import { agentName } from "./agents";
import type { WorkItemDetail } from "./types";

interface Props {
  item: WorkItemDetail;
  /** The live stream dropped and the page is polling. */
  offline: boolean;
  /** Scroll the output to this many pixels on open instead of following the bottom. */
  scrollTo?: number;
}

/** Go's chat page of a work item's current agent: the crumbs down to the agent above Go's own chat. */
export function GoChatPage({ item, offline, scrollTo }: Props) {
  const agent = item.agents.findLast((a) => !a.parent);
  const crumbs = [
    { label: "Work items", open: () => (window.location.hash = "#issues"), testId: "crumb-work-items" },
    { label: `${item.id} ${item.title}`, open: () => (window.location.hash = `#work-item/${item.id}`) },
    { label: agent ? agentName(item.agents, agent) : item.station, open: null, testId: "crumb-current" },
  ];
  return (
    <>
      <Breadcrumb crumbs={crumbs} />
      <AgentChat item={item} offline={offline} scrollTo={scrollTo} />
    </>
  );
}
