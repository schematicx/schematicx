import type { SignInLocked, SignInRequest } from "./types";

/** The one way to reach the server: the browser's fetch, or a fake in tests and on the fixtures page. */
export type Fetcher = (path: string, init?: RequestInit) => Promise<Response>;

export type SignInResult =
  | { kind: "ok" }
  | { kind: "wrong" }
  | { kind: "locked"; retryAfterMinutes: number }
  | { kind: "offline" };

export type SessionStatus = "signed-in" | "signed-out" | "offline";

export interface Api {
  signIn(token: string): Promise<SignInResult>;
  getSession(): Promise<SessionStatus>;
}

export class UnexpectedResponseError extends Error {
  constructor(request: string, status: number) {
    super(`${request}: unexpected status ${status}`);
    this.name = "UnexpectedResponseError";
  }
}

function isLockedBody(body: unknown): body is SignInLocked {
  return typeof body === "object" && body !== null && typeof (body as SignInLocked).retryAfterMinutes === "number";
}

// fetch rejects with a TypeError only when the request never got an answer.
async function send(fetcher: Fetcher, path: string, init?: RequestInit): Promise<Response | "offline"> {
  try {
    return await fetcher(path, init);
  } catch (err) {
    if (err instanceof TypeError) return "offline";
    throw err;
  }
}

export function createApi(fetcher: Fetcher = (path, init) => fetch(path, init)): Api {
  return {
    /**
     * POST /api/session `{ token }`.
     * 204 signed in (the server sets the session cookie), 401 wrong token, 429 `{ retryAfterMinutes }` locked out.
     */
    async signIn(token) {
      const request: SignInRequest = { token };
      const res = await send(fetcher, "/api/session", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(request),
      });
      if (res === "offline") return { kind: "offline" };
      if (res.status === 204) return { kind: "ok" };
      if (res.status === 401) return { kind: "wrong" };
      if (res.status === 429) {
        const body: unknown = await res.json();
        if (isLockedBody(body)) return { kind: "locked", retryAfterMinutes: body.retryAfterMinutes };
      }
      throw new UnexpectedResponseError("POST /api/session", res.status);
    },

    /** GET /api/session: 204 signed in, 401 not. */
    async getSession() {
      const res = await send(fetcher, "/api/session");
      if (res === "offline") return "offline";
      if (res.status === 204) return "signed-in";
      if (res.status === 401) return "signed-out";
      throw new UnexpectedResponseError("GET /api/session", res.status);
    },
  };
}
