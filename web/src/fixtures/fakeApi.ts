import { createApi, type Api } from "../api";
import { strictFetch, type Answer } from "../lib/strictFetch";
import type { Route } from "../router";

const SIGN_IN_ANSWERS: Record<string, Answer> = {
  wrong: { status: 401 },
  locked: { status: 429, body: { retryAfterMinutes: 12 } },
  offline: "network down",
};

/** The server as the fixtures page shows it: signed out on `#token…`, and signing in as `state=` says. */
export function fakeApi(route: Route): Api {
  const state = route.params.state;
  return createApi(
    strictFetch({
      "GET /api/session": { status: route.page === "token" ? 401 : 204 },
      "POST /api/session": (state !== undefined && Object.hasOwn(SIGN_IN_ANSWERS, state) && SIGN_IN_ANSWERS[state]) || {
        status: 204,
      },
    }),
  );
}

/** The states in which the fixtures page pastes the sample token and presses Continue. */
export const SIGN_IN_STATES = Object.keys(SIGN_IN_ANSWERS);
