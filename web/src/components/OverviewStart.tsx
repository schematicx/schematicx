import { useCallback } from "react";
import type { Api } from "../api";
import { useAnswer } from "../lib/useAnswer";
import { Building, type BuildingFloor } from "./Building";
import { FactoryMapPage } from "./FactoryMapPage";
import { OfflineBanner } from "./OfflineBanner";

type StartAnswer = { kind: "map" } | { kind: "building"; floors: BuildingFloor[] } | { kind: "offline" };

// GET /api/factories names no stations, so each floor's stations come from that factory's map.
async function loadStart(api: Api): Promise<StartAnswer> {
  const list = await api.getFactories();
  if (list.kind === "offline") return list;
  if (list.factories.length < 2) return { kind: "map" };
  const maps = await Promise.all(list.factories.map((f) => api.getFactoryMap(f.key)));
  if (maps.some((m) => m.kind === "offline")) return { kind: "offline" };
  // A factory whose map is gone was removed after the list was read; it gets no floor.
  const floors = list.factories.flatMap((factory, i) => {
    const map = maps[i];
    return map?.kind === "ok" ? [{ factory, stations: map.map.stations, workItems: map.map.workItemWires }] : [];
  });
  return { kind: "building", floors };
}

/**
 * `#overview` without a factory: the building of every factory when there are two or more, else the one map, opened at
 * `zoom` with `station`'s panel open as the hash asks. The building opens at `zoom` too, or fitted when it is null, and
 * finds `find`.
 */
export function OverviewStart({ api, zoom, station, find = "" }: { api: Api; zoom: number | null; station: string | null; find?: string }) {
  const { answer, offline } = useAnswer(
    useCallback(() => loadStart(api), [api]),
    { poll: true },
  );
  if (!answer) return offline ? <OfflineBanner /> : null;
  if (answer.kind === "map") return <FactoryMapPage api={api} factoryKey={null} zoom={zoom} station={station} />;
  return <Building floors={answer.floors} zoom={zoom} find={find} />;
}
