import type { DraftProblem } from "./draftProblems";

export interface EditPullRequest {
  pullRequest: number;
  url: string;
}

export interface EditRefusal {
  message: string;
  problems: DraftProblem[];
}

export type OpenResult = { ok: true; opened: EditPullRequest } | { ok: false; refusal: EditRefusal };

const FAILED = "The pull request was not opened. Try again.";

/** Sends the edit (`POST /api/factories/{key}/edits`) so the engine opens a pull request; never rejects. */
export async function openEditPullRequest(
  key: string,
  body: { changes: { path: string; content: string }[]; deletes: string[] },
  fetcher: typeof fetch = fetch,
): Promise<OpenResult> {
  try {
    const response = await fetcher(`/api/factories/${encodeURIComponent(key)}/edits`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ changes: body.changes, deletes: body.deletes }),
    });
    const answer = (await response.json().catch(() => null)) as {
      message?: unknown;
      problems?: unknown;
      pullRequest?: unknown;
      url?: unknown;
    } | null;
    if (response.ok && typeof answer?.pullRequest === "number" && typeof answer.url === "string") {
      return { ok: true, opened: { pullRequest: answer.pullRequest, url: answer.url } };
    }
    const problems = Array.isArray(answer?.problems) ? (answer.problems as DraftProblem[]) : [];
    const message = typeof answer?.message === "string" && answer.message !== "" ? answer.message : FAILED;
    return { ok: false, refusal: { message, problems } };
  } catch {
    return { ok: false, refusal: { message: FAILED, problems: [] } };
  }
}
