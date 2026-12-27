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

export function issueUrl(workItem: { repo: string; number?: number | undefined }): string | null {
  return workItem.number === undefined ? null : safeIssueUrl(`https://github.com/${workItem.repo}/issues/${workItem.number}`);
}

const REPO = /^[\w.-]+\/[\w.-]+$/;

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

/** The line for the factory's own update of a PR's branch with its base; `pr` is the PR's number when known. */
export function branchUpdatedText(pr: number | undefined): string {
  return `Updated the branch of ${pr === undefined ? "the PR" : `PR #${pr}`} with its base`;
}
