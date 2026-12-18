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

export function issueUrl(workItem: { repo: string; number?: number }): string | null {
  return workItem.number === undefined ? null : safeIssueUrl(`https://github.com/${workItem.repo}/issues/${workItem.number}`);
}

/** Time of day as "14:05". */
export function clockTime(at: number): string {
  return at > 0 ? new Date(at).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false }) : "";
}
