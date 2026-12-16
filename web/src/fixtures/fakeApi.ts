import { createApi, type Api } from "../api";
import { strictFetch, type Answer } from "../lib/strictFetch";
import type { Route } from "../router";
import type { WorkItemWire, WorkItemsResponse } from "../types";
import type { WorkItemSummary } from "../data/types";
import { GITHUB_ERROR, REPOSITORIES, TRIGGER_LABEL, WORK_ITEMS } from "./sample";

const SIGN_IN_ANSWERS: Record<string, Answer> = {
  wrong: { status: 401 },
  locked: { status: 429, body: { retryAfterMinutes: 12 } },
  offline: "network down",
};

const SAMPLE_YEAR = 2026;
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

// The sample's "3 Dec 14:20" is read as local time, so the page formats it back to the same text in any time zone.
function startedAt(started: string): string {
  const [day, month, time] = started.split(" ");
  const [hour, minute] = (time ?? "").split(":").map(Number);
  return new Date(SAMPLE_YEAR, MONTHS.indexOf(month ?? ""), Number(day), hour, minute).toISOString();
}

function elapsedSeconds(elapsed: string): number {
  const [minutes, seconds] = elapsed.split(" ").map((part) => Number.parseInt(part, 10));
  return (minutes ?? 0) * 60 + (seconds ?? 0);
}

function toWire(item: WorkItemSummary): WorkItemWire {
  const { started, elapsed, ...rest } = item;
  const wire: WorkItemWire = { ...rest, startedAt: startedAt(started) };
  if (elapsed !== undefined) wire.elapsedSeconds = elapsedSeconds(elapsed);
  return wire;
}

function workItemsAnswer(route: Route): Answer {
  const body: WorkItemsResponse = {
    items: route.flags.has("empty") ? [] : WORK_ITEMS.map(toWire),
    repos: REPOSITORIES,
    triggerLabel: TRIGGER_LABEL,
    github: route.flags.has("github-error") ? { ok: false, error: GITHUB_ERROR } : { ok: true },
  };
  return { status: 200, body };
}

/**
 * The server as the fixtures page shows it: signed out on `#token…`, and signing in as `state=` says.
 * The flag `empty` empties the work items list; `github-error` makes GitHub unreadable.
 */
export function fakeApi(route: Route): Api {
  const state = route.params.state;
  return createApi(
    strictFetch({
      "GET /api/session": { status: route.page === "token" ? 401 : 204 },
      "POST /api/session": (state !== undefined && Object.hasOwn(SIGN_IN_ANSWERS, state) && SIGN_IN_ANSWERS[state]) || {
        status: 204,
      },
      "GET /api/work-items": workItemsAnswer(route),
    }),
  );
}

/** The states in which the fixtures page pastes the sample token and presses Continue. */
export const SIGN_IN_STATES = Object.keys(SIGN_IN_ANSWERS);
