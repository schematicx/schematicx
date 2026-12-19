import { Breadcrumb } from "../components/Breadcrumb";
import { Overview } from "../components/Overview";
import { WorkItemHeader } from "../components/WorkItemHeader";
import type { Crumb } from "../lib/breadcrumb";
import type { WorkItem } from "../types";

interface Props {
  workItem: WorkItem;
  /** The floor the work item was opened from, by its key; null when it was opened from Work items. */
  fromFloor: string | null;
}

const go = (hash: string) => () => (window.location.hash = hash);

/** Go's work item page of one of its sample work items: Go's crumbs above the old header and overview Go draws. */
export function GoWorkItemPage({ workItem, fromFloor }: Props) {
  const current: Crumb = { label: `${workItem.ref} ${workItem.title}`, open: null, testId: "crumb-current" };
  const crumbs: Crumb[] = fromFloor === null
    ? [{ label: "Work items", open: go("#issues"), testId: "crumb-work-items" }, current]
    : [
        { label: "Factory Overview", open: go("#overview"), testId: "crumb-overview" },
        { label: `${fromFloor} floor`, open: go(`#overview/factory=${fromFloor}`), testId: "crumb-factory" },
        current,
      ];
  const openStation = () => (window.location.hash = `#work-item/${workItem.id}/agent=${workItem.open ?? ""}`);
  return (
    <div className="ticket-page" data-testid="page-ticket">
      <Breadcrumb crumbs={crumbs} />
      <WorkItemHeader workItem={workItem} stations={[]} />
      <Overview
        workItem={workItem}
        stations={[]}
        onOpenStation={openStation}
        onMessageStation={openStation}
        timelineExpanded={false}
        onExpandTimeline={() => undefined}
      />
    </div>
  );
}
