import { useEffect, useRef, useState } from "react";
import type { DryRunResult, Edit } from "../api";
import type { EditProblemWire } from "../types";
import type { StationFiles } from "./draftMap";
import { draftProblems } from "./draftProblems";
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

/** A problem as the page shows it; one about a starts_on label names that label. */
export type ShownProblem = EditProblemWire & { label?: string };

const sameProblem = (a: EditProblemWire, b: EditProblemWire) => a.station === b.station && a.message === b.message;

/**
 * The unreadable files' problems, then the engine's for the other stations, then the ones `found` in the draft's front
 * matter that the engine did not name. An engine problem found in the draft too shows as found, so it keeps its label.
 */
export function mergeProblems(local: EditProblemWire[], engine: EditProblemWire[], found: ShownProblem[] = []): ShownProblem[] {
  const unreadable = new Set(local.map((p) => p.station));
  const readable = (p: EditProblemWire) => p.station === undefined || !unreadable.has(p.station);
  const named = engine.filter(readable).map((p) => found.find((f) => sameProblem(f, p)) ?? p);
  const unnamed = found.filter((f) => readable(f) && !engine.some((p) => sameProblem(f, p)));
  return [...local, ...named, ...unnamed];
}

/**
 * The problems of `draft` of factory `factoryKey` against `base`: the local ones at once, and the engine's from a dry run sent once typing pauses
 * for DRY_RUN_PAUSE_MS. A draft that already differs when it first arrives, a kept one, is checked without a pause, and an answer for an older draft is dropped.
 */
export function useDryRun(
  check: (edit: Edit) => Promise<DryRunResult>,
  draft: StationFiles | null,
  base: StationFiles | null,
  factoryKey: string,
): ShownProblem[] {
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
  return draft ? mergeProblems(localProblems(draft), engine, draftProblems(draft, factoryKey)) : [];
}
