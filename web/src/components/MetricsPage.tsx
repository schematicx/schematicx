import {
  axisDays,
  calendarMonths,
  dayKey,
  dayOfIso,
  dayStart,
  daysBetween,
  factoryCounts,
  inHistory,
  monthTitle,
  monthWeeks,
  PRESETS,
  rangeKey,
  rangeLabel,
  shiftMonth,
  shortDay,
  spendingStations,
  tokensLabel,
  linearScale,
  logScale,
  MIN_LINES,
  scaleValues,
  usageSummary,
  type MergedPullRequest,
  type MetricsLine,
  type MetricsMenu,
  type MetricsRoute,
  type MetricsScale,
  type MetricsSmall,
  type MetricsWindow,
  type UsageFactory,
  type UsageRange,
  type UsageSummary,
} from "../lib/usage";
import { useState, type ReactNode } from "react";
import { cleanText, clockTime } from "../lib/text";
import { FilterRow, PickerMenu, type FilterPicker, type FilterSort } from "./FilterRow";

interface Props {
  /** Every merged PR, in any order. */
  prs: MergedPullRequest[];
  /** Every factory in order, with its stations in route order. */
  factories: UsageFactory[];
  /** The factory, station, period and open menu the page shows. */
  route: MetricsRoute;
  onRoute: (route: MetricsRoute) => void;
  now: number;
}

// The chart's box, as the design draws it: 700 x 300 with room for the axis labels left and under.
const W = 700;
const H = 300;
const LEFT = 44;
const RIGHT = 8;
const TOP = 10;
const BOTTOM = 26;

function yAxis(kind: MetricsScale, values: number[]) {
  const plot = H - TOP - BOTTOM;
  if (kind === "linear") {
    const scale = linearScale(values);
    return { ticks: scale.ticks, y: (value: number) => TOP + plot * (1 - value / scale.max) };
  }
  const scale = logScale(values);
  const lo = Math.log(scale.min);
  const hi = Math.log(scale.max);
  return { ticks: scale.ticks, y: (value: number) => TOP + plot * (1 - (Math.log(value) - lo) / (hi - lo)) };
}

// The API gives factories no colour; the design dots them in its order, which is the server's order by key.
const FACTORY_DOTS = ["oklch(0.66 0.15 30)", "oklch(0.68 0.12 230)", "oklch(0.66 0.08 160)"];

const CARD_W = 230;
const CARD_GAP = 14;
const CARD_H = 120;

const prKey = (pr: MergedPullRequest) => `${pr.repo}#${pr.number}`;

const prName = (pr: MergedPullRequest) => pr.ref ?? `#${pr.number}`;

const linesLabel = (lines: number) => (lines === 1 ? "1 line" : `${lines} lines`);

const dotLabel = (pr: MergedPullRequest, value: number) =>
  `${prName(pr)} · ${cleanText(pr.title)} · ${tokensLabel(value)} per 100 lines · ${linesLabel(pr.changedLines)}`;

function Card({ pr, value, cx, cy }: { pr: MergedPullRequest; value: number; cx: number; cy: number }) {
  const left = cx + CARD_GAP + CARD_W > W - RIGHT;
  const style = {
    ...(left ? { right: `${W - cx + CARD_GAP}px` } : { left: `${cx + CARD_GAP}px` }),
    top: `${Math.min(Math.max(cy - 30, 0), H - CARD_H)}px`,
  };
  return (
    <div className="us-card" data-testid="metrics-card" style={style}>
      <span className="us-card-ref">{prName(pr)}</span>
      <span className="us-card-title">{cleanText(pr.title)}</span>
      <span className="us-card-v">
        {tokensLabel(value)} <i>per 100 lines</i>
      </span>
      <span className="us-card-meta">
        {linesLabel(pr.changedLines)} · merged {shortDay(pr.mergedAt)}, {clockTime(pr.mergedAt)}
      </span>
      {pr.changedLines < MIN_LINES && <span className="us-card-note">Under 20 lines: not in the median, the line or the scale</span>}
    </div>
  );
}

interface ChartProps {
  summary: UsageSummary;
  scale: MetricsScale;
  small: MetricsSmall;
  /** The PR number whose card shows until the pointer or focus moves; null to follow them only. */
  hover: number | null;
  onMove: () => void;
}

function Chart({ summary, scale, small, hover, onMove }: ChartProps) {
  const [active, setActive] = useState<string | null>(null);
  const { trend, range } = summary;
  const points = small === "hide" ? summary.points.filter(({ pr }) => pr.changedLines >= MIN_LINES) : summary.points;
  const { ticks, y } = yAxis(scale, scaleValues(summary.points));
  const x = (days: number) => LEFT + ((W - LEFT - RIGHT) * days) / range.days;
  const dotY = (value: number) => Math.max(y(value), TOP);
  const shown = hover !== null ? points.find(({ pr }) => pr.number === hover) : points.find(({ pr }) => prKey(pr) === active);
  return (
    <div className="us-plot">
      <svg className="us-chart" data-testid="metrics-chart" width={W} height={H} viewBox={`0 0 ${W} ${H}`}>
        {ticks.map((tick) => {
          const at = Number(y(tick).toFixed(1));
          return (
            <g key={tick}>
              <line className="us-grid" x1={LEFT} x2={W - RIGHT} y1={at} y2={at} />
              <text className="us-ax" x={LEFT - 8} y={at + 3} textAnchor="end">
                {tokensLabel(tick)}
              </text>
            </g>
          );
        })}
        {axisDays(range.days).map((day) => {
          const centre = x(day + 0.5);
          const end = centre + 24 > W;
          return (
            <text key={day} className="us-ax" x={(end ? W : centre).toFixed(1)} y={H - 6} textAnchor={end ? "end" : "middle"}>
              {shortDay(dayStart(range.first, day))}
            </text>
          );
        })}
        {points.map(({ pr, value, x: at }) => {
          const key = prKey(pr);
          const on = shown !== undefined && key === prKey(shown.pr);
          const cx = x(at).toFixed(1);
          const cy = dotY(value).toFixed(1);
          const open = () => {
            setActive(key);
            onMove();
          };
          const close = () => {
            setActive(null);
            onMove();
          };
          return (
            <g key={key} className="us-pt" tabIndex={0} role="img" aria-label={dotLabel(pr, value)} data-testid={`metrics-pr-${pr.number}`} onPointerEnter={open} onPointerLeave={close} onFocus={open} onBlur={close}>
              {y(value) < TOP && (
                <path className="us-over" data-testid={`metrics-over-${pr.number}`} d={`M${x(at) - 3.5} ${TOP - 6}L${x(at)} ${TOP - 11}L${x(at) + 3.5} ${TOP - 6}Z`} />
              )}
              <circle className={`${pr.changedLines < MIN_LINES ? "us-ring" : "us-dot"}${on ? " on" : ""}`} cx={cx} cy={cy} r={on ? "4.5" : "3.2"} />
              <circle className="us-hit" cx={cx} cy={cy} r="9" />
            </g>
          );
        })}
        {trend.length > 1 && <polyline className="us-trend" data-testid="metrics-trend" points={trend.map(([at, value]) => `${x(at).toFixed(1)},${y(value).toFixed(1)}`).join(" ")} />}
      </svg>
      {shown && <Card pr={shown.pr} value={shown.value} cx={x(shown.x)} cy={dotY(shown.value)} />}
    </div>
  );
}

const SCALES: { key: MetricsScale; words: string }[] = [
  { key: "linear", words: "Linear" },
  { key: "log", words: "Log" },
];

const SMALLS: { key: MetricsSmall; words: string }[] = [
  { key: "show", words: "Show" },
  { key: "hide", words: "Hide" },
];

const LINES: { key: MetricsLine; words: string; legend: string | null }[] = [
  { key: "ratio", words: "Ratio", legend: "ratio: tokens per 100 lines" },
  { key: "weighted-median", words: "Weighted median", legend: "median, weighted by lines" },
  { key: "median", words: "Median", legend: "median" },
  { key: "off", words: "Off", legend: null },
];

const WINDOWS: MetricsWindow[] = [1, 3, 7];

const windowWords = (days: MetricsWindow) => (days === 1 ? "1 day" : `${days} days`);

const WEEKDAYS = ["M", "T", "W", "T", "F", "S", "S"];

interface CalendarProps {
  range: UsageRange;
  /** The right-hand month as `YYYY-MM`; null for the month of the period's last day. */
  month: string | null;
  /** The first clicked day while the calendar waits for the last; null when none is clicked. */
  start: number | null;
  prs: MergedPullRequest[];
  now: number;
  onMonth: (month: string) => void;
  onDay: (day: number) => void;
}

interface MonthGridProps {
  month: string;
  band: UsageRange;
  prs: MergedPullRequest[];
  now: number;
  nav: [ReactNode, ReactNode];
  onDay: (day: number) => void;
  onHover: (day: number | null) => void;
}

function MonthGrid({ month, band, prs, now, nav, onDay, onHover }: MonthGridProps) {
  const today = dayStart(now);
  const dayClass = (day: number) => {
    const names = ["us-day"];
    if (!inHistory(day, now, prs)) names.push("off");
    if (day === today) names.push("today");
    if (day === band.first || day === band.last) names.push("end");
    else if (day > band.first && day < band.last) names.push("in");
    if (band.first !== band.last && day === band.first) names.push("a");
    if (band.first !== band.last && day === band.last) names.push("b");
    return names.join(" ");
  };
  return (
    <div className="us-mon">
      <div className="us-mh">
        {nav[0]}
        <span>{monthTitle(month)}</span>
        {nav[1]}
      </div>
      <div className="us-grid7">
        {WEEKDAYS.map((name, i) => (
          <span key={i} className="us-wd">
            {name}
          </span>
        ))}
        {monthWeeks(month)
          .flat()
          .map((day, i) =>
            day === null ? (
              <span key={`blank-${i}`} />
            ) : (
              <button
                key={day}
                type="button"
                className={dayClass(day)}
                disabled={!inHistory(day, now, prs)}
                data-testid={`metrics-day-${dayKey(day)}`}
                onClick={() => onDay(day)}
                onMouseEnter={() => onHover(day)}
                onMouseLeave={() => onHover(null)}
              >
                {new Date(day).getDate()}
              </button>
            ),
          )}
      </div>
    </div>
  );
}

function pendingRange(start: number, end: number): UsageRange {
  const first = Math.min(start, end);
  const last = Math.max(start, end);
  return { period: rangeKey(first, last), first, last, days: daysBetween(first, last) + 1 };
}

// Two months side by side with ‹ and › on their outer corners, the period filled, and its length under them.
// After a first click the band runs from that day to the day under the pointer instead.
function Calendar({ range, month, start, prs, now, onMonth, onDay }: CalendarProps) {
  const [hovered, setHovered] = useState<number | null>(null);
  const months = calendarMonths(range, month, now, prs);
  const pointed = start !== null && hovered !== null && hovered !== start && inHistory(hovered, now, prs) ? hovered : null;
  const band = start === null ? range : pendingRange(start, pointed ?? start);
  const grid = (side: string, nav: [ReactNode, ReactNode]) => (
    <MonthGrid month={side} band={band} prs={prs} now={now} nav={nav} onDay={onDay} onHover={setHovered} />
  );
  const navButton = (id: string, glyph: string, enabled: boolean, to: string) => (
    <button type="button" className={enabled ? "us-nav" : "us-nav off"} disabled={!enabled} data-testid={id} onClick={() => onMonth(to)}>
      {glyph}
    </button>
  );
  const blank = <span className="us-nav" />;
  return (
    <div className="us-cal" data-testid="metrics-calendar">
      <div className="us-mons">
        {grid(months.left, [navButton("metrics-month-prev", "‹", months.canPrev, months.left), blank])}
        {grid(months.right, [blank, navButton("metrics-month-next", "›", months.canNext, shiftMonth(months.right, 1))])}
      </div>
      <div className="us-foot" data-testid="metrics-calendar-range">
        {start !== null && pointed === null ? (
          <>
            {shortDay(start)} – <span className="us-ask">pick the last day</span>
          </>
        ) : (
          <>
            {rangeLabel(band)} <span className="us-ask">· {band.days === 1 ? "1 day" : `${band.days} days`}</span>
          </>
        )}
      </div>
    </div>
  );
}

export function MetricsPage({ prs, factories, route: given, onRoute, now }: Props) {
  // The loaded hover=<n> whose card the pointer or focus has moved on from; the page then writes the hash without it.
  const [dropped, setDropped] = useState<number | null>(null);
  if (given.hover === null && dropped !== null) setDropped(null);
  const route = given.hover !== null && given.hover === dropped ? { ...given, hover: null } : given;
  const factory = factories.some((f) => f.key === route.factory) ? route.factory : null;
  const stations = spendingStations(prs, factories);
  const station = stations.find((s) => s.name === route.station) ?? null;
  const filter = { factory, station: station?.name ?? null };
  const summary = usageSummary(prs, filter, route.period, now, route.line, route.window);
  const line = LINES.find((l) => l.key === route.line) ?? LINES[0]!;
  const { range } = summary;
  const label = rangeLabel(range);
  const counts = factoryCounts(prs, filter.station, range, factories.map((f) => f.key));
  const startDay = route.start === null ? null : dayOfIso(route.start);
  const start = startDay !== null && inHistory(startDay, now, prs) ? startDay : null;
  const pickDay = (day: number) => {
    if (start === null) onRoute({ ...route, start: dayKey(day) });
    // Keeps `month`: the months would otherwise jump to the range's last month, away from where the user picked.
    else onRoute({ ...route, period: rangeKey(Math.min(start, day), Math.max(start, day)), start: null });
  };
  const menuOpener = (menu: MetricsMenu) => (open: boolean) => {
    const next = open ? menu : null;
    if (next !== route.menu) onRoute({ ...route, menu: next, month: null, start: null });
  };
  const factoryPicker: FilterPicker = {
    id: "metrics-factory",
    label: "Factory",
    value: factories.find((f) => f.key === factory)?.name ?? "All",
    open: route.menu === "factory",
    onOpen: menuOpener("factory"),
    options: [
      { key: "all", label: "All factories", checked: factory === null, count: counts[""], onChoose: () => onRoute({ ...route, factory: null, menu: null }) },
      ...factories.map((f, i) => ({
        key: f.key,
        label: f.name,
        checked: factory === f.key,
        count: counts[f.key] ?? 0,
        dot: FACTORY_DOTS[i % FACTORY_DOTS.length],
        onChoose: () => onRoute({ ...route, factory: f.key, menu: null }),
      })),
    ],
  };
  const stationPicker: FilterPicker = {
    id: "metrics-station",
    label: "Station",
    value: station?.title ?? "All",
    open: route.menu === "station",
    onOpen: menuOpener("station"),
    options: [
      { key: "all", label: "All stations", checked: station === null, onChoose: () => onRoute({ ...route, station: null, menu: null }) },
      ...stations.map((s) => ({ key: s.name, label: s.title, checked: station?.name === s.name, onChoose: () => onRoute({ ...route, station: s.name, menu: null }) })),
    ],
  };
  const periodPicker: FilterSort = {
    id: "metrics-period",
    label: "Period",
    text: label,
    open: route.menu === "period",
    onOpen: menuOpener("period"),
    options: [
      ...PRESETS.map((p) => ({ key: p.key, label: p.words, checked: range.period === p.key, onChoose: () => onRoute({ ...route, period: p.key, month: null, start: null }) })),
      { key: "custom", label: "Custom", checked: !PRESETS.some((p) => p.key === range.period) },
    ],
    side: <Calendar range={range} month={route.month} start={start} prs={prs} now={now} onMonth={(month) => onRoute({ ...route, month })} onDay={pickDay} />,
  };
  const linePicker: FilterPicker = {
    id: "metrics-line",
    label: "Line",
    value: line.words,
    open: route.menu === "line",
    onOpen: menuOpener("line"),
    options: LINES.map((l) => ({ key: l.key, label: l.words, checked: l.key === line.key, onChoose: () => onRoute({ ...route, line: l.key, menu: null }) })),
  };
  const windowPicker: FilterPicker = {
    id: "metrics-window",
    label: "Window",
    value: windowWords(route.window),
    open: route.menu === "window",
    onOpen: menuOpener("window"),
    options: WINDOWS.map((days) => ({
      key: String(days),
      label: windowWords(days),
      checked: days === route.window,
      onChoose: () => onRoute({ ...route, window: days, menu: null }),
    })),
  };
  const scaleSwitch = (
    <span className="us-scale" data-testid="metrics-scale">
      {SCALES.map(({ key, words }) => (
        <button
          key={key}
          type="button"
          className={route.scale === key ? "us-sc on" : "us-sc"}
          aria-pressed={route.scale === key}
          data-testid={`metrics-scale-${key}`}
          onClick={() => {
            if (route.scale !== key) onRoute({ ...route, scale: key });
          }}
        >
          {words}
        </button>
      ))}
    </span>
  );
  const smallSwitch = (
    <span className="us-small">
      <span className="us-optl">Small PRs</span>
      <span className="us-scale" data-testid="metrics-small">
        {SMALLS.map(({ key, words }) => (
          <button
            key={key}
            type="button"
            className={route.small === key ? "us-sc on" : "us-sc"}
            aria-pressed={route.small === key}
            data-testid={`metrics-small-${key}`}
            onClick={() => {
              if (route.small !== key) onRoute({ ...route, small: key });
            }}
          >
            {words}
          </button>
        ))}
      </span>
    </span>
  );
  const days = range.days === 1 ? "day" : `${range.days} days`;
  return (
    <div className="us-root" data-testid="page-metrics">
      <div className="bar" data-testid="page-bar">
        <h1 className="bar-title">Metrics</h1>
      </div>
      <div className="us-scroll">
        <div className="us-page">
          <FilterRow pickers={[factoryPicker, stationPicker]} sort={periodPicker} />
          <div className="us-head" data-testid="metrics-head">
            <div className="us-stat">
              <div className="us-big" data-testid="metrics-median">
                {summary.median === null ? "–" : tokensLabel(summary.median)}
              </div>
              <div className="us-l">tokens per 100 changed lines</div>
              <div className="us-s">median by lines, {label}</div>
            </div>
            {summary.change !== null && summary.before !== null && (
              <div className="us-stat">
                <div className={`us-big${summary.change < 0 ? " down" : summary.change > 0 ? " up" : ""}`} data-testid="metrics-change">
                  {summary.change < 0 ? "↓ " : summary.change > 0 ? "↑ " : ""}
                  {Math.abs(summary.change)}%
                </div>
                <div className="us-l">vs the {days} before</div>
                <div className="us-s">was {tokensLabel(summary.before)}</div>
              </div>
            )}
            <div className="us-stat">
              <div className="us-big" data-testid="metrics-count">
                {summary.points.length}
              </div>
              <div className="us-l">merged PRs</div>
              <div className="us-s">{label}</div>
            </div>
          </div>
          <div className="us-options" data-testid="metrics-options">
            <div className="us-opts">
              <PickerMenu picker={linePicker} />
              <PickerMenu picker={windowPicker} />
            </div>
            <div className="us-opts">
              {smallSwitch}
              {scaleSwitch}
            </div>
          </div>
          {summary.points.length > 0 ? (
            <>
              <Chart
                summary={summary}
                scale={route.scale}
                small={route.small}
                hover={route.hover}
                onMove={() => {
                  if (route.hover !== null) setDropped(route.hover);
                }}
              />
              <div className="us-legend" data-testid="metrics-legend">
                <span>
                  <i className="us-ldot" />a merged PR
                </span>
                {route.small === "show" && (
                  <span>
                    <i className="us-lring" />
                    under 20 lines, not in the median
                  </span>
                )}
                {line.legend !== null && (
                  <span>
                    <i className="us-lline" />
                    {route.window}-day {line.legend}
                  </span>
                )}
              </div>
            </>
          ) : (
            <div className="us-none" data-testid="metrics-empty">
              No merged PRs in this period.
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
