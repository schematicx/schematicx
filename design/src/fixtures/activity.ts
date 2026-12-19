import type { ActivityEvent, ActivityKind } from "../lib/activity";
import type { WorkItem } from "../types";
import { FACTORIES, snapshot } from "./world";

// The design's sample history (reference 0024): 180 days whose last is today, which the design fixes to Mon 23 Nov.
// The same days and times on the page's own day, so today's 10 events hold on any clock.
const DAYS = 180;
const TODAY = DAYS - 1;
const DESIGN_TODAY = Date.UTC(2026, 10, 23);
const DAY_MS = 86_400_000;
const KINDS: ActivityKind[] = ["merged", "moved", "need", "fail"];

// The design's agent stations per template, with its names ("spec review"), which its sentences quote.
const CORE_STATIONS = ["triage", "spec", "spec review", "plan", "build", "review", "fix", "merge"];
const MINIMAL_STATIONS = ["triage", "build", "review", "merge"];

interface Drawn {
  workItem: WorkItem;
  factory: string;
  stations: string[];
}

// Every work item of every floor in floor order, as the design draws from them.
const POOL: Drawn[] = FACTORIES.flatMap((floor) =>
  snapshot([], 0, floor.key).workItems.map((workItem) => ({ workItem, factory: floor.key, stations: floor.key === "core" ? CORE_STATIONS : MINIMAL_STATIONS })),
);

function drawn(factory: string, id: string): Drawn {
  const found = POOL.find((entry) => entry.factory === factory && entry.workItem.id === id);
  if (!found) throw new Error(`no work item ${id} on floor ${factory} in the fixture world`);
  return found;
}

interface Sample {
  /** 0 is the oldest day, TODAY is today. */
  day: number;
  time: string;
  from: Drawn;
  kind: ActivityKind;
  text: string;
}

const TODAY_EVENTS: [string, string, string, ActivityKind, string][] = [
  ["14:32", "118", "core", "moved", "moved from build to review"],
  ["14:20", "140", "core", "need", "is waiting for you to merge"],
  ["14:05", "39", "core", "fail", "failed at build"],
  ["13:48", "127", "core", "merged", "was merged (PR #129)"],
  ["13:12", "12", "minimal", "moved", "moved from triage to build"],
  ["12:55", "57", "bugs", "need", "is waiting for you to merge"],
  ["12:40", "121", "core", "merged", "was merged (PR #123)"],
  ["11:58", "55", "bugs", "moved", "moved from triage to build"],
  ["11:20", "42", "core", "need", "asks you a question at spec"],
  ["09:30", "135", "core", "moved", "moved from spec to plan"],
];

function sentence(kind: ActivityKind, stations: string[], at: number, pr: number): string {
  const from = stations[at]!;
  const to = stations[at + 1]!;
  if (kind === "merged") return `was merged (PR #${pr})`;
  if (kind === "moved") return `moved from ${from} to ${to}`;
  if (kind === "need") return `was waiting for you at ${to}`;
  return `failed at ${to}`;
}

// The design's generator step for step: the same seed, the same draws in the same order, and its own sort of each day,
// whose ties the engine breaks the same way on both pages.
function designSamples(): Sample[] {
  const out: Sample[] = TODAY_EVENTS.map(([time, id, factory, kind, text]) => ({ day: TODAY, time, from: drawn(factory, id), kind, text }));
  let seed = 7;
  const random = () => {
    seed = (seed * 9301 + 49297) % 233280;
    return seed / 233280;
  };
  let pr = 60;
  for (let d = TODAY - 1; d >= 0; d--) {
    const weekday = (new Date(DESIGN_TODAY - (TODAY - d) * DAY_MS).getUTCDay() + 6) % 7;
    const r = (d * 37 + 11) % 7;
    const mix = weekday > 4 ? [r % 2 === 0 ? 1 : 0, r % 3, 0, 0] : [1 + (r % 5), 3 + ((d * 13) % 7), (d * 7) % 3, (d * 11) % 9 === 0 ? 1 : 0];
    const day: Sample[] = [];
    for (let k = 0; k < mix.length; k++) {
      for (let i = 0; i < mix[k]!; i++) {
        const from = POOL[Math.floor(random() * POOL.length)]!;
        const at = Math.floor(random() * (from.stations.length - 1));
        const kind = KINDS[k]!;
        if (kind === "merged") pr += 3;
        const text = sentence(kind, from.stations, at, pr);
        const hour = String(9 + Math.floor(random() * 9)).padStart(2, "0");
        const minute = String(Math.floor(random() * 60)).padStart(2, "0");
        day.push({ day: d, time: `${hour}:${minute}`, from, kind, text });
      }
    }
    day.sort((a, b) => (a.time < b.time ? 1 : -1));
    out.push(...day);
  }
  return out;
}

const SAMPLES = designSamples();

/** The design's sample history, newest first, with its last day on the local day of `now`. */
export function sampleHistory(now: number): ActivityEvent[] {
  const today = new Date(now);
  return SAMPLES.map(({ day, time, from, kind, text }) => {
    const hour = Number(time.slice(0, 2));
    const minute = Number(time.slice(3, 5));
    const at = new Date(today.getFullYear(), today.getMonth(), today.getDate() - (TODAY - day), hour, minute).getTime();
    const { workItem } = from;
    return { at, kind, workItem: workItem.id, ref: workItem.ref, repo: workItem.repo, number: workItem.number, title: workItem.title, factory: from.factory, text };
  });
}
