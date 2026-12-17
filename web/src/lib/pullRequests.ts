import type { WorkItemWire } from "../types";

/** `merged`: the PR is merged; `needs-you`: the work item waits for the person to merge this PR; `open`: in review. */
export type PullRequestState = "merged" | "needs-you" | "open";

export interface PullRequestRow {
  pr: { number: number; url: string; merged?: boolean };
  workItem: WorkItemWire;
  state: PullRequestState;
  /** When the work item's current station started, in epoch ms; the row's age counts from it. */
  since: number;
}

/** One row per work item that has a PR, newest `startedAt` first, then PR number descending. */
export function pullRequestRows(items: WorkItemWire[]): PullRequestRow[] {
  return items
    .flatMap((workItem): PullRequestRow[] => {
      const { pr } = workItem;
      if (!pr) return [];
      const state = pr.merged ? "merged" : workItem.waitingPr === pr.number ? "needs-you" : "open";
      return [{ pr, workItem, state, since: Date.parse(workItem.startedAt) }];
    })
    .sort((a, b) => b.since - a.since || b.pr.number - a.pr.number);
}
