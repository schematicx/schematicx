import { useState, type FocusEvent, type KeyboardEvent, type MouseEvent } from "react";
import type { FactoryWire, MapStationWire, WorkItemWire } from "../types";
import { buildingView, glowDelays, workItemDot, type BlockView } from "../lib/building";
import { overviewHash, workItemFromMapHash } from "../lib/overviewRoute";

export interface BuildingFloor {
  factory: FactoryWire;
  stations: MapStationWire[];
  workItems: WorkItemWire[];
}

const open = (key: string) => {
  window.location.hash = overviewHash(key);
};

const openOnKey = (key: string) => (e: KeyboardEvent) => {
  if (e.key !== "Enter" && e.key !== " ") return;
  e.preventDefault();
  open(key);
};

// A row opens its work item, not the floor its card sits on.
const keepToRow = (e: MouseEvent | KeyboardEvent) => e.stopPropagation();

const CARD = { x: 10, y: 6, width: 260, row: 26 };

function StationCard({ floorKey, block }: { floorKey: string; block: BlockView }) {
  return (
    <foreignObject x={block.dotX + CARD.x} y={block.dotY + CARD.y} width={CARD.width} height={CARD.row * block.workItems.length + 12}>
      <div className="bld-card" data-testid={`station-card-${floorKey}-${block.station}`}>
        {block.workItems.map((workItem) => (
          <a
            key={workItem.id}
            className="bld-row"
            data-testid={`station-row-${workItem.id}`}
            href={workItemFromMapHash(workItem.id, floorKey)}
            onClick={keepToRow}
            onKeyDown={keepToRow}
          >
            <i className={`br-dot ${workItemDot(workItem)}`} />
            {!workItem.scheduledBy && <span className="br-id">#{workItem.issue} </span>}
            <span className="br-title">{workItem.title}</span>
          </a>
        ))}
      </div>
    </foreignObject>
  );
}

/**
 * The Overview of several factories: each factory a floor of one isometric building, floor 1 at the bottom, with a
 * block per agent station and a dot on each block that holds open work items. Clicking a floor or its label opens that
 * factory's map; hovering or focusing a block lists its work items, each linking to its page.
 */
export function Building({ floors }: { floors: BuildingFloor[] }) {
  const [pointed, setPointed] = useState<{ key: string; station: string } | null>(null);
  const view = buildingView(floors.map((f) => ({ key: f.factory.key, stations: f.stations, workItems: f.workItems })));
  const delays = glowDelays(view.floors);
  const leave = (key: string, station: string) => setPointed((p) => (p?.key === key && p.station === station ? null : p));
  const blur = (key: string, station: string) => (e: FocusEvent) => {
    if (!e.currentTarget.contains(e.relatedTarget as Node | null)) leave(key, station);
  };
  return (
    <div className="ov-page" data-testid="page-overview">
      <div className="bar" data-testid="page-bar">
        <h1 className="bar-title">Overview</h1>
      </div>
      <div className="canvas building-canvas" data-testid="canvas">
        <svg className="building" data-testid="building" width={view.width} height={view.height} viewBox={`0 0 ${view.width} ${view.height}`}>
          {view.floors.map((floor, floorIndex) => {
            const { factory } = floors[floorIndex]!;
            return (
              <g
                key={floor.key}
                className="bld-floor"
                data-testid={`floor-${floor.key}`}
                role="link"
                tabIndex={0}
                aria-label={`Floor ${floor.number}: ${factory.name}`}
                onClick={() => open(floor.key)}
                onKeyDown={openOnKey(floor.key)}
              >
                <polygon className="bld-side l" points={floor.left} />
                <polygon className="bld-side r" points={floor.right} />
                <polygon className="bld-top" points={floor.top} />
                {floor.blocks.map((block) => (
                  <polygon key={block.station} className="bld-block" data-testid={`floor-block-${floor.key}-${block.station}`} points={block.points}>
                    <title>{block.title}</title>
                  </polygon>
                ))}
                {floor.blocks.map((block, blockIndex) => {
                  if (!block.dot) return null;
                  const cx = block.dotX.toFixed(1);
                  const cy = block.dotY.toFixed(1);
                  const shown = pointed?.key === floor.key && pointed.station === block.station;
                  return (
                    <g
                      key={block.station}
                      className="bld-station"
                      data-testid={`floor-station-${floor.key}-${block.station}`}
                      tabIndex={0}
                      aria-label={`${block.title}: ${block.workItems.length} open`}
                      onMouseEnter={() => setPointed({ key: floor.key, station: block.station })}
                      onMouseLeave={() => leave(floor.key, block.station)}
                      onFocus={() => setPointed({ key: floor.key, station: block.station })}
                      onBlur={blur(floor.key, block.station)}
                    >
                      <polygon className="bld-station-hit" points={block.points} />
                      {block.running && (
                        <ellipse
                          className="bld-glow"
                          data-testid={`bld-glow-${floor.key}-${block.station}`}
                          cx={cx}
                          cy={cy}
                          rx={30}
                          ry={17}
                          style={{ animationDelay: `${delays[floorIndex]?.[blockIndex] ?? 0}s` }}
                        />
                      )}
                      <circle className={`bld-dot ${block.dot}`} data-testid={`bld-dot-${floor.key}-${block.station}`} cx={cx} cy={cy} r={4.5} />
                      {shown && <StationCard floorKey={floor.key} block={block} />}
                    </g>
                  );
                })}
                <line className="bld-tick" x1={floor.tick.x1} y1={floor.tick.y} x2={floor.tick.x2} y2={floor.tick.y} />
                <g className="bld-label" data-testid={`floor-label-${floor.key}`} transform={`translate(${floor.label.x} ${floor.label.y})`}>
                  <rect className="bld-letter-box" x={0} y={-10} width={20} height={20} rx={5} style={{ fill: factory.color }} />
                  <text className="bld-letter" x={10} y={0}>
                    {factory.letter}
                  </text>
                  <text className="bld-name" x={28} y={0}>
                    <tspan data-testid={`bld-name-${floor.key}`}>{factory.name}</tspan>
                    <tspan className="bld-open" data-testid={`bld-open-${floor.key}`} dx={8}>
                      {floor.stats.open}
                    </tspan>
                    {floor.stats.needsYou > 0 && (
                      <tspan className="bld-need" data-testid={`bld-need-${floor.key}`} dx={8}>
                        {floor.stats.needsYou}
                      </tspan>
                    )}
                    {floor.stats.failed && (
                      <tspan className="bld-fail" data-testid={`bld-fail-${floor.key}`} dx={8} aria-label="failed">
                        ●
                      </tspan>
                    )}
                  </text>
                </g>
              </g>
            );
          })}
        </svg>
      </div>
    </div>
  );
}
