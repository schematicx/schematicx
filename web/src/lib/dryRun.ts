import { useEffect, useRef, useState } from "react";
import type { DryRunResult, Edit } from "../api";
import type { EditProblemWire } from "../types";
import type { StationFiles } from "./draftMap";
import { parseStation } from "./stationText";

/** How long typing must pause before the draft is checked again. */
export const DRY_RUN_PAUSE_MS = 600;

/** The files whose text differs from the loaded ones and the paths of the files removed; null when nothing changed. */
export function editOf(draft: StationFiles, base: StationFiles): Edit | null {
  const before = new Map(base.stations.map((f) => [f.name, f.raw]));
  const kept = new Set(draft.stations.map((f) => f.name));
  const changes = draft.stations.filter((f) => before.get(f.name) !== f.raw).map((f) => ({ path: f.path, content: f.raw }));
  const deletes = base.stations.filter((f) => !kept.has(f.name)).map((f) => f.path);
  return changes.length === 0 && deletes.length === 0 ? null : { changes, deletes };
}

/** The problems the page finds without the server: each station file whose text does not read as front matter and a prompt. */
export function localProblems(draft: StationFiles): EditProblemWire[] {
  return draft.stations.flatMap((file) => {
    const parsed = parseStation(file.raw);
    return "error" in parsed ? [{ file: file.path, station: file.name, message: `line ${parsed.error.line}: ${parsed.error.message}` }] : [];
  });
}

/** The local problems, then the engine's for stations without a local one, whose text the engine could not read either. */
export function mergeProblems(local: EditProblemWire[], engine: EditProblemWire[]): EditProblemWire[] {
  const unreadable = new Set(local.map((p) => p.station));
  return [...local, ...engine.filter((p) => p.station === undefined || !unreadable.has(p.station))];
}

/**
 * The problems of `draft` against `base`: the local ones at once, and the engine's from a dry run sent once typing pauses
 * for DRY_RUN_PAUSE_MS. A draft that already differs when it first arrives, a kept one, is checked without a pause, and an answer for an older draft is dropped.
 */
export function useDryRun(check: (edit: Edit) => Promise<DryRunResult>, draft: StationFiles | null, base: StationFiles | null): EditProblemWire[] {
  const [engine, setEngine] = useState<EditProblemWire[]>([]);
  const latest = useRef(0);
  const checked = useRef(false);
  useEffect(() => {
    const seq = ++latest.current;
    if (draft === null || base === null) return;
    const first = !checked.current;
    checked.current = true;
    const edit = editOf(draft, base);
    if (edit === null) {
      setEngine([]);
      return;
    }
    const send = () =>
      void check(edit).then(
        (result) => {
          if (seq === latest.current && result.kind === "ok") setEngine(result.problems);
        },
        () => undefined,
      );
    if (first) {
      send();
      return;
    }
    const timer = setTimeout(send, DRY_RUN_PAUSE_MS);
    return () => clearTimeout(timer);
  }, [check, draft, base]);
  return mergeProblems(draft ? localProblems(draft) : [], engine);
}
