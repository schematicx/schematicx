import type { WorkItemSummary } from "../data/types";
import type { WorkItemWire } from "../types";

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

function startedText(startedAt: string, timeZone?: string): string {
  const parts = new Intl.DateTimeFormat("en-GB", {
    day: "numeric",
    month: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
    timeZone,
  }).formatToParts(new Date(startedAt));
  const part = (type: Intl.DateTimeFormatPartTypes) => parts.find((p) => p.type === type)?.value ?? "";
  return `${Number(part("day"))} ${MONTHS[Number(part("month")) - 1]} ${part("hour")}:${part("minute")}`;
}

function elapsedText(seconds: number): string {
  const whole = Math.max(0, Math.floor(seconds));
  const h = Math.floor(whole / 3600);
  const m = Math.floor((whole % 3600) / 60);
  const s = whole % 60;
  const two = (n: number) => String(n).padStart(2, "0");
  return h > 0 ? `${h}h ${two(m)}m` : `${m}m ${two(s)}s`;
}

/** A wire work item as the list shows it: started "3 Dec 14:20" in `timeZone` (default local), elapsed "4m 12s". */
export function toWorkItemSummary(wire: WorkItemWire, timeZone?: string): WorkItemSummary {
  const summary: WorkItemSummary = {
    id: wire.id,
    issue: wire.issue,
    title: wire.title,
    repo: wire.repo,
    station: wire.station,
    status: wire.status,
    started: startedText(wire.startedAt, timeZone),
  };
  if (wire.status === "running" && wire.elapsedSeconds !== undefined) {
    summary.elapsed = elapsedText(wire.elapsedSeconds);
  }
  return summary;
}
