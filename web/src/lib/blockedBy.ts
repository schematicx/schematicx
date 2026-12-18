import type { WorkItem } from "../issueTypes";

export function blockedByText(blockers: number[] | undefined): string | null {
  if (!blockers || blockers.length === 0) return null;
  const more = blockers.length - 1;
  return more === 0 ? `Blocked by #${blockers[0]}` : `Blocked by #${blockers[0]} and ${more} more`;
}

export function heldText(workItem: WorkItem): string | null {
  return workItem.status === "held" ? blockedByText(workItem.blockers) : null;
}
