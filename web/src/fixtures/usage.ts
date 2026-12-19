import type { MergedPullRequest } from "../lib/usage";
import type { UsageFactoryWire } from "../types";

// The design's sample merged PRs (reference 0047, which adds B-14, C-31 and nine cheaper core PRs to 0039's): 5 to 15 a day for 60 days whose last is today, which the design fixes
// to Mon 23 Nov. The same days on the page's own day, so the chart holds on any clock.
const DAYS = 60;
const TODAY = DAYS - 1;
const DAY_MS = 86_400_000;

// Each station's usual share of a work item's tokens, in the design's order; the design names spec_review "spec review".
const SHARE: [string, number][] = [
  ["triage", 3],
  ["spec", 8],
  ["spec_review", 3],
  ["plan", 6],
  ["build", 44],
  ["review", 21],
  ["fix", 14],
  ["merge", 1],
];
const CORE_STATIONS = ["triage", "spec", "spec_review", "plan", "build", "review", "fix", "merge"];
const MINIMAL_STATIONS = ["triage", "build", "review", "merge"];

interface Sample {
  /** 0 is the oldest day, TODAY is today. */
  day: number;
  /** The merge's place in its day, from 0 to 1. */
  at: number;
  number: number;
  floor: string;
  lines: number;
  /** Tokens per 100 changed lines, in thousands. */
  value: number;
  shares: Record<string, number>;
  ref?: string;
  title?: string;
}

// The design's generator step for step: the same seed and the same draws in the same order.
function designSamples(): Sample[] {
  let seed = 11;
  const random = () => {
    seed = (seed + 0x6d2b79f5) | 0;
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  const gauss = () => {
    let sum = 0;
    for (let i = 0; i < 6; i++) sum += random();
    return (sum - 3) / Math.sqrt(0.5);
  };
  const out: Sample[] = [];
  let number = 400;
  for (let day = 0; day <= TODAY; day++) {
    const count = 5 + Math.floor(random() * 11);
    const base = 108 - day * 0.6;
    for (let i = 0; i < count; i++) {
      const r = random();
      const floor = r < 0.6 ? "core" : r < 0.85 ? "bugs" : "minimal";
      const value = Math.max(16, base * Math.exp(gauss() * 0.42) * (random() < 0.03 ? 3 + random() * 2 : 1));
      const shares: Record<string, number> = {};
      const stations = floor === "core" ? CORE_STATIONS : MINIMAL_STATIONS;
      for (const [name, share] of SHARE) if (stations.includes(name)) shares[name] = share * (0.6 + random() * 0.8);
      const tiny = random() < 0.08;
      const lines = tiny ? 1 + Math.floor(random() * 19) : Math.round(Math.exp(3 + random() * 3.8));
      // A small PR still pays the fixed stations (triage, spec, review), so its cost per line is higher.
      const cost = tiny ? value * (1.5 + random() * 1.5) : value;
      out.push({ day, at: (i + 0.5) / count, number: ++number, floor, lines, value: cost, shares });
    }
  }
  return out;
}

const FLOOR_LETTERS: Record<string, string> = { bugs: "B", core: "C", minimal: "M" };

const TITLES = [
  "Prorate seat changes mid-cycle",
  "Export invoices as CSV",
  "Retry flaky uploads",
  "Team invites by link",
  "Snap guides between frames",
  "Dark mode for code blocks",
  "Bump eslint to 9",
  "Paginate the audit log",
  "Wrong count after archiving",
  "Bulk seat import from CSV",
  "Trim noisy log lines",
  "Group seats by cost centre",
];

function usualShares(floor: string): Record<string, number> {
  const stations = floor === "core" ? CORE_STATIONS : MINIMAL_STATIONS;
  return Object.fromEntries(SHARE.filter(([name]) => stations.includes(name)));
}

// One 1-line PR at 70.7M per 100 lines, then one big dear PR and cheaper ones after it, so a 3-day weighted median
// sticks to the big one while the ratio falls.
function designAdditions(): Sample[] {
  const out: Sample[] = [
    { day: TODAY - 5, at: 0.55, number: 2001, floor: "bugs", lines: 1, value: 70_700, shares: usualShares("bugs"), ref: "B-14", title: "Fix a typo in the retry log" },
    { day: TODAY - 3, at: 0.3, number: 2002, floor: "core", lines: 7000, value: 150, shares: usualShares("core"), ref: "C-31", title: "Rewrite the invoice engine" },
  ];
  for (let j = 0; j < 9; j++) {
    out.push({ day: TODAY - 2 + Math.floor(j / 3), at: 0.2 + (j % 3) * 0.3, number: 2003 + j, floor: "core", lines: 90 + j * 17, value: 38 + ((j * 7) % 15), shares: usualShares("core") });
  }
  return out;
}

const SAMPLES = [...designSamples(), ...designAdditions()].sort((a, b) => a.day + a.at - (b.day + b.at));

/** The design's sample merged PRs of `repo`, oldest first, with the last day on the local day of `now`. */
export function sampleUsage(now: number, repo: string): MergedPullRequest[] {
  const today = new Date(now);
  return SAMPLES.map(({ day, at, number, floor, lines, value, shares, ref, title }) => {
    const start = new Date(today.getFullYear(), today.getMonth(), today.getDate() - (TODAY - day)).getTime();
    const total = Object.values(shares).reduce((sum, n) => sum + n, 0);
    const tokens = (value * 1000 * lines) / 100;
    return {
      repo,
      number,
      ref: ref ?? `${FLOOR_LETTERS[floor]}-${number - 360}`,
      title: title ?? TITLES[number % TITLES.length]!,
      floor,
      mergedAt: start + Math.floor(at * DAY_MS),
      changedLines: lines,
      tokens: Object.fromEntries(Object.entries(shares).map(([name, share]) => [name, (tokens * share) / total])),
    };
  });
}

/** The factories ordered by key, as the server lists them; bugs runs the minimal chain. */
export const USAGE_FACTORIES: UsageFactoryWire[] = [
  { key: "bugs", name: "bugs", letter: "B", stations: MINIMAL_STATIONS },
  { key: "core", name: "core", letter: "C", stations: CORE_STATIONS },
  { key: "minimal", name: "minimal", letter: "M", stations: MINIMAL_STATIONS },
];
