import { useCallback, useEffect, useState } from "react";
import type { Api } from "../api";
import type { TokenState } from "../components/TokenCard";

export type Session =
  | { status: "loading" }
  | { status: "signed-in" }
  | { status: "signed-out"; token: TokenState; lockedMinutes?: number };

export interface SessionControl {
  session: Session;
  /** Resolves with the token page's state after the attempt, or null once signed in. */
  signIn(token: string): Promise<TokenState | null>;
}

/** Asks the server for the session once, then signs in with a pasted token. */
export function useSession(api: Api): SessionControl {
  const [session, setSession] = useState<Session>({ status: "loading" });

  useEffect(() => {
    let active = true;
    api.getSession().then(
      (status) => {
        if (!active) return;
        if (status === "signed-in") setSession({ status: "signed-in" });
        else setSession({ status: "signed-out", token: status === "offline" ? "offline" : "empty" });
      },
      () => active && setSession({ status: "signed-out", token: "offline" }),
    );
    return () => {
      active = false;
    };
  }, [api]);

  const signIn = useCallback(
    async (token: string) => {
      const result = await api.signIn(token).catch(() => ({ kind: "offline" }) as const);
      switch (result.kind) {
        case "ok":
          setSession({ status: "signed-in" });
          return null;
        case "wrong":
          setSession({ status: "signed-out", token: "wrong" });
          return "wrong";
        case "locked":
          setSession({ status: "signed-out", token: "locked", lockedMinutes: result.retryAfterMinutes });
          return "locked";
        case "offline":
          setSession({ status: "signed-out", token: "offline" });
          return "offline";
      }
    },
    [api],
  );

  return { session, signIn };
}
