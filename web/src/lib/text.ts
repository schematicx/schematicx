// Titles come from GitHub; control and bidi-override characters could hide what the owner reads. ZWJ stays for emoji.
const UNSAFE = /(?!‍)[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/gu;

export function cleanText(text: string): string {
  return text.replace(UNSAFE, " ").replace(/ {2,}/g, " ").trim();
}

// A link from the server is opened only if it is an issue on github.com.
const ISSUE = /^https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/issues\/\d+$/;

export function safeIssueUrl(url: unknown): string | null {
  return typeof url === "string" && ISSUE.test(url) ? url : null;
}

const REPO = /^[\w.-]+\/[\w.-]+$/;

/** The issue's link on GitHub; null without an issue number or before the work item's repo is set (repo ''). */
export function issueUrl(workItem: { repo: string; number?: number | undefined }): string | null {
  if (workItem.number === undefined || workItem.number <= 0 || !REPO.test(workItem.repo)) return null;
  return safeIssueUrl(`https://github.com/${workItem.repo}/issues/${workItem.number}`);
}

/** The work item's repo, or the words for one not set yet. */
export function repoText(repo: string): string {
  return repo === "" ? NO_REPO : cleanText(repo);
}

export const NO_REPO = "No repo chosen yet";

export function pullUrl(repo: string, pr: number): string | null {
  return REPO.test(repo) && Number.isInteger(pr) && pr > 0 ? `https://github.com/${repo}/pull/${pr}` : null;
}

// A link from the server is opened only if it is a pull request on github.com.
const PULL = /^https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/pull\/\d+$/;

export function safePullUrl(url: unknown): string | null {
  return typeof url === "string" && PULL.test(url) ? url : null;
}

/** Time of day as "14:05". */
export function clockTime(at: number): string {
  return at > 0 ? new Date(at).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false }) : "";
}

export function elapsed(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

/** The line for a skipped event: no agent ran at station, as its skip conditions were met. */
export function skippedText(station: string): string {
  return `Skipped ${station}: its conditions were met`;
}

/** The line for the factory's request that GitHub update a PR's branch with its base; `pr` is its number when known. */
export function branchUpdatedText(pr: number | undefined): string {
  return `Requested a branch update of ${pr === undefined ? "the PR" : `PR #${pr}`} with its base`;
}

/** The line for a wait on GitHub that ran out of time before GitHub reported checks or a merge state on the PR. */
export function unreportedText(pr: number | undefined): string {
  return `Timed out waiting for GitHub on ${pr === undefined ? "the PR" : `PR #${pr}`}`;
}

/** What a call shows when its run no longer runs and recorded no answer to it. */
export const NO_ANSWER_TEXT = "no answer recorded";
