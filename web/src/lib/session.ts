import type { Api } from "../api";

/** The sign-in token in the address's `#t=<token>`, or null when there is none. */
export function tokenFrom(hash: string): string | null {
  return new URLSearchParams(hash.replace(/^#/, "")).get("t");
}

/** Whether the server has a session; null when it cannot be reached or answers something unexpected. */
export async function readSession(api: Api): Promise<boolean | null> {
  try {
    const status = await api.getSession();
    return status === "offline" ? null : status === "signed-in";
  } catch {
    return null;
  }
}

/** Whether the server accepted the token and started a session. */
export async function signInWithToken(token: string, api: Api): Promise<boolean> {
  try {
    return await api.signIn(token);
  } catch {
    return false;
  }
}
