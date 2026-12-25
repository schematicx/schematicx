import { useState } from "react";
import type { PullRequestReview } from "../types";
import { clockTime } from "../lib/text";

// A pull request's reviewers on its row: each reviewer's GitHub avatar with GitHub's icon for where their review stands,
// on a small disc ringed 1px in the state's colour.

type State = PullRequestReview["state"];

const REVIEW_WORDS: Record<State, string> = {
  requested: "review requested",
  commented: "commented",
  changes_requested: "requested changes",
  approved: "approved",
  dismissed: "review dismissed",
};

// GitHub's own icons for a reviewer's state, from Primer Octicons (MIT, © GitHub Inc.), as GitHub's Reviewers list shows
// them: check, file diff, comment bubble, and the dot for an open request. Dismissed has no icon there; it gets skip.
const OCTICON: Record<State, string> = {
  approved:
    "M13.78 4.22a.75.75 0 0 1 0 1.06l-7.25 7.25a.75.75 0 0 1-1.06 0L2.22 9.28a.751.751 0 0 1 .018-1.042.751.751 0 0 1 1.042-.018L6 10.94l6.72-6.72a.75.75 0 0 1 1.06 0Z",
  changes_requested:
    "M1 1.75C1 .784 1.784 0 2.75 0h7.586c.464 0 .909.184 1.237.513l2.914 2.914c.329.328.513.773.513 1.237v9.586A1.75 1.75 0 0 1 13.25 16H2.75A1.75 1.75 0 0 1 1 14.25Zm1.75-.25a.25.25 0 0 0-.25.25v12.5c0 .138.112.25.25.25h10.5a.25.25 0 0 0 .25-.25V4.664a.25.25 0 0 0-.073-.177l-2.914-2.914a.25.25 0 0 0-.177-.073ZM8 3.25a.75.75 0 0 1 .75.75v1.5h1.5a.75.75 0 0 1 0 1.5h-1.5v1.5a.75.75 0 0 1-1.5 0V7h-1.5a.75.75 0 0 1 0-1.5h1.5V4A.75.75 0 0 1 8 3.25Zm-3 8a.75.75 0 0 1 .75-.75h4.5a.75.75 0 0 1 0 1.5h-4.5a.75.75 0 0 1-.75-.75Z",
  commented:
    "M1 2.75C1 1.784 1.784 1 2.75 1h10.5c.966 0 1.75.784 1.75 1.75v7.5A1.75 1.75 0 0 1 13.25 12H9.06l-2.573 2.573A1.458 1.458 0 0 1 4 13.543V12H2.75A1.75 1.75 0 0 1 1 10.25Zm1.75-.25a.25.25 0 0 0-.25.25v7.5c0 .138.112.25.25.25h2a.75.75 0 0 1 .75.75v2.19l2.72-2.72a.749.749 0 0 1 .53-.22h4.5a.25.25 0 0 0 .25-.25v-7.5a.25.25 0 0 0-.25-.25Z",
  requested: "M8 4a4 4 0 1 1 0 8 4 4 0 0 1 0-8Z",
  dismissed:
    "M8 0a8 8 0 1 1 0 16A8 8 0 0 1 8 0ZM1.5 8a6.5 6.5 0 1 0 13 0 6.5 6.5 0 0 0-13 0Zm9.78-2.22-5.5 5.5a.749.749 0 0 1-1.275-.326.749.749 0 0 1 .215-.734l5.5-5.5a.751.751 0 0 1 1.042.018.751.751 0 0 1 .018 1.042Z",
};

// Only GitHub's avatar host is loaded, so a reviewer's data cannot make the page fetch from anywhere else.
const GITHUB_AVATARS = "https://avatars.githubusercontent.com/";

/** What a face says on hover and to a screen reader: "CodeRabbit: review requested at 11:48". */
function reviewLabel(r: PullRequestReview): string {
  const time = r.at === undefined ? "" : clockTime(r.at);
  return `${r.name}: ${REVIEW_WORDS[r.state]}${time === "" ? "" : ` at ${time}`}`;
}

/** The reviewer's GitHub avatar: square for agents and apps, round for people; the name's first letter without one. */
function Avatar({ r }: { r: PullRequestReview }) {
  const [failed, setFailed] = useState(false);
  const shape = `pr-face-avatar ${r.kind === "person" ? "round" : "square"}`;
  if (r.avatar?.startsWith(GITHUB_AVATARS) && !failed) {
    return <img className={shape} src={r.avatar} alt="" width={22} height={22} onError={() => setFailed(true)} />;
  }
  return <span className={`${shape} letter`}>{r.name.charAt(0).toUpperCase()}</span>;
}

function Face({ r }: { r: PullRequestReview }) {
  const label = reviewLabel(r);
  return (
    <span className={`pr-face ${r.state}`} title={label} aria-label={label} role="img" data-testid={`review-${r.login}`}>
      <Avatar r={r} />
      <span className="pr-face-badge" aria-hidden="true">
        <svg width="9" height="9" viewBox="0 0 16 16">
          <path d={OCTICON[r.state]} />
        </svg>
      </span>
    </span>
  );
}

/** The reviewers at the end of a pull request's row, in the order given. */
export function ReviewFaces({ reviews }: { reviews: PullRequestReview[] }) {
  const approved = reviews.filter((r) => r.state === "approved").length;
  return (
    <span className="pr-faces" role="group" aria-label={`Reviewers: ${approved} of ${reviews.length} approved`}>
      {reviews.map((r) => (
        <Face key={r.login} r={r} />
      ))}
    </span>
  );
}
