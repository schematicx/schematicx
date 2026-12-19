import type { Api } from "../api";
import type { DraftProblem } from "./draftProblems";
import { engineProblem } from "./dryRun";

export interface EditPullRequest {
  pullRequest: number;
  url: string;
}

export interface EditRefusal {
  message: string;
  problems: DraftProblem[];
}

/** `saved`: Go wrote the edit into a definition folder that has no GitHub checkout, so no pull request was opened. */
export type OpenResult = { ok: true; opened: EditPullRequest } | { ok: true; saved: true } | { ok: false; refusal: EditRefusal };

const FAILED = "The pull request was not opened. Try again.";
const REFUSED = "The engine refused the edit.";

/** Sends the edit (`POST /api/factories/{key}/edits`) so the engine saves it or opens a pull request; never rejects. */
export async function openEditPullRequest(
  key: string,
  body: { changes: { path: string; content: string }[]; deletes: string[] },
  api: Pick<Api, "saveEdit">,
): Promise<OpenResult> {
  try {
    const result = await api.saveEdit(key, { changes: body.changes, deletes: body.deletes });
    switch (result.kind) {
      case "opened":
        return { ok: true, opened: { pullRequest: result.pullRequest, url: result.url } };
      case "saved":
        return { ok: true, saved: true };
      case "problems":
        return { ok: false, refusal: { message: REFUSED, problems: result.problems.map(engineProblem) } };
      case "refused":
        return { ok: false, refusal: { message: result.message, problems: [] } };
      case "offline":
        return { ok: false, refusal: { message: FAILED, problems: [] } };
    }
  } catch {
    return { ok: false, refusal: { message: FAILED, problems: [] } };
  }
}

/** A pull request as `OWNER/REPO#<number>` when its URL is on GitHub, else `#<number>`. */
export function pullRequestLabel(url: string, number: number): string {
  const match = /github\.com\/([^/]+\/[^/]+)\/pull\/\d+/.exec(url);
  return match ? `${match[1]}#${number}` : `#${number}`;
}
