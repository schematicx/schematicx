import type { KeyboardEvent } from "react";
import type { FactoryWire, MapStationWire } from "../types";
import { buildingView } from "../lib/building";
import { overviewHash } from "../lib/overviewRoute";

export interface BuildingFloor {
  factory: FactoryWire;
  stations: MapStationWire[];
}

const open = (key: string) => {
  window.location.hash = overviewHash(key);
};

const openOnKey = (key: string) => (e: KeyboardEvent) => {
  if (e.key !== "Enter" && e.key !== " ") return;
  e.preventDefault();
  open(key);
};

/**
 * The Overview of several factories: each factory a floor of one isometric building, floor 1 at the bottom, with a
 * block per agent station. Clicking a floor or its label opens that factory's map.
 */
export function Building({ floors }: { floors: BuildingFloor[] }) {
  const view = buildingView(floors.map((f) => ({ key: f.factory.key, stations: f.stations })));
  return (
    <div className="ov-page" data-testid="page-overview">
      <div className="bar" data-testid="page-bar">
        <h1 className="bar-title">Overview</h1>
      </div>
      <div className="canvas building-canvas" data-testid="canvas">
        <svg className="building" data-testid="building" width={view.width} height={view.height} viewBox={`0 0 ${view.width} ${view.height}`}>
          {view.floors.map((floor, index) => {
            const { factory } = floors[index]!;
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
                <line className="bld-tick" x1={floor.tick.x1} y1={floor.tick.y} x2={floor.tick.x2} y2={floor.tick.y} />
                <g className="bld-label" data-testid={`floor-label-${floor.key}`} transform={`translate(${floor.label.x} ${floor.label.y})`}>
                  <rect className="bld-letter-box" x={0} y={-10} width={20} height={20} rx={5} style={{ fill: factory.color }} />
                  <text className="bld-letter" x={10} y={0}>
                    {factory.letter}
                  </text>
                  <text className="bld-name" x={28} y={0}>
                    {factory.name}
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
