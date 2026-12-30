import type { Api } from "../api";
import type { StationFiles } from "../issueTypes";
import type { EditProblemWire } from "../types";
import type { DraftProblem } from "./draftProblems";
import { serializeStation } from "./stationText";

interface EditBody {
  changes: { path: string; content: string }[];
  deletes: string[];
}

/** The files that differ from the loaded ones and the paths of the stations and broken files removed; null when nothing changed. */
export function editBody(draft: StationFiles, loaded: StationFiles): EditBody | null {
  const before = new Map(loaded.stations.map((f) => [f.name, f]));
  const kept = new Set(draft.stations.map((f) => f.name));
  const changes = draft.stations
    .filter((f) => JSON.stringify({ ...f, raw: "" }) !== JSON.stringify({ ...before.get(f.name), raw: "" }))
    .map((f) => ({ path: f.path, content: serializeStation({ frontMatter: f.frontMatter, prompt: f.prompt }) }));
  const deletes = [...loaded.stations.filter((f) => !kept.has(f.name)).map((f) => f.path), ...(draft.brokenDeletes ?? []).map((d) => d.path)];
  return changes.length === 0 && deletes.length === 0 ? null : { changes, deletes };
}

// Go's loader names no rule or severity: each fault refuses the edit, and its front-matter key stands for the rule.
export function engineProblem(wire: EditProblemWire): DraftProblem {
  return { station: wire.station ?? null, ...(wire.key ? { key: wire.key } : {}), rule: wire.key ?? "check", severity: "error", message: wire.message };
}

/** Asks the engine to check an edit without writing it (`POST /api/factories/{key}/edits` with `dryRun`). */
export async function fetchDryRunProblems(key: string, body: EditBody, api: Pick<Api, "checkEdit">): Promise<DraftProblem[]> {
  const result = await api.checkEdit(key, body);
  if (result.kind === "offline") throw new Error(`engine check of factory '${key}' got no answer`);
  return result.problems.map(engineProblem);
}

/** The local problems followed by the engine's that match no local one on station and message, as the local rules repeat the loader's messages. */
export function mergeProblems(local: DraftProblem[], engine: DraftProblem[]): DraftProblem[] {
  const known = new Set(local.map((p) => `${p.station}\u0000${p.message}`));
  return [...local, ...engine.filter((p) => !known.has(`${p.station}\u0000${p.message}`))];
}
