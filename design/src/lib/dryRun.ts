import type { StationFiles } from "../types";
import type { DraftProblem } from "./draftProblems";
import { serializeStation } from "./stationText";

interface EditBody {
  changes: { path: string; content: string }[];
  deletes: string[];
  dryRun: true;
}

/** The files that differ from the loaded ones and the paths of the stations removed; null when nothing changed. */
export function editBody(draft: StationFiles, loaded: StationFiles): EditBody | null {
  const before = new Map(loaded.stations.map((f) => [f.name, f]));
  const kept = new Set(draft.stations.map((f) => f.name));
  const changes = draft.stations
    .filter((f) => JSON.stringify({ ...f, raw: "" }) !== JSON.stringify({ ...before.get(f.name), raw: "" }))
    .map((f) => ({ path: f.path, content: serializeStation({ frontMatter: f.frontMatter, prompt: f.prompt }) }));
  const deletes = loaded.stations.filter((f) => !kept.has(f.name)).map((f) => f.path);
  return changes.length === 0 && deletes.length === 0 ? null : { changes, deletes, dryRun: true };
}

/** Asks the engine to check an edit without writing it (`POST /api/factories/{key}/edits` with `dryRun`); rejects on anything but 2xx. */
export async function fetchDryRunProblems(key: string, body: EditBody, fetcher: typeof fetch = fetch): Promise<DraftProblem[]> {
  const response = await fetcher(`/api/factories/${encodeURIComponent(key)}/edits`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  if (!response.ok) throw new Error(`engine check of factory '${key}' failed: ${response.status}`);
  const answer = (await response.json()) as { problems?: DraftProblem[] };
  if (!Array.isArray(answer.problems)) throw new Error(`engine check of factory '${key}' answered no problems`);
  return answer.problems;
}

/** The local problems followed by the engine's that match no local one on station and rule. */
export function mergeProblems(local: DraftProblem[], engine: DraftProblem[]): DraftProblem[] {
  const known = new Set(local.map((p) => `${p.station}\u0000${p.rule}`));
  return [...local, ...engine.filter((p) => !known.has(`${p.station}\u0000${p.rule}`))];
}
