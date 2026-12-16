// The server's wire types, written by hand to match internal/httpapi.

/** POST /api/session's request body. */
export interface SignInRequest {
  token: string;
}

/** POST /api/session's body with status 429. */
export interface SignInLocked {
  retryAfterMinutes: number;
}
