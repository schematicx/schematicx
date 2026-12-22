import { useCallback, useEffect, useState } from "react";
import type { Api } from "../api";
import type { TokenState } from "../components/TokenCard";

type Session =
  | { status: "loading" }
  | { status: "signed-in" }
  | { status: "signed-out"; token: TokenState; lockedMinutes?: number };

export interface SessionControl {
  session: Session;
  /** Resolves with the token page's state after the attempt, or null once signed in. */
  signIn: (token: string) => Promise<TokenState | null>;
  /** Shows the token page again, for a session the server no longer accepts. */
  signOut: () => void;
}

/** Asks the server for the session once, then signs in with a pasted token; a lock-out ends after its minutes. */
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

  useEffect(() => {
    if (session.status !== "signed-out" || session.lockedMinutes === undefined) return;
    const unlock = setTimeout(() => setSession({ status: "signed-out", token: "empty" }), session.lockedMinutes * 60_000);
    return () => clearTimeout(unlock);
  }, [session]);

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

  const signOut = useCallback(() => setSession({ status: "signed-out", token: "empty" }), []);

  return { session, signIn, signOut };
}
