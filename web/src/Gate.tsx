import { useCallback, useEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import type { Api } from "./api";
import { NoPassword } from "./components/SignIn";
import { readSession, signInWithToken, tokenFrom } from "./lib/session";

const TOKEN_REFUSED = "That sign-in link did not work. Open the newest link the server printed when it started.";

type Screen = { kind: "loading" } | { kind: "page" } | { kind: "sign-in"; notice?: string };

/**
 * Shows the page once there is a session, redeeming the address's `#t=<token>` sign-in link first, and the sign-in
 * screen otherwise. Its children are handed the way back to the sign-in screen, taken only once the server says the
 * session is gone.
 */
export function Gate({ api, children }: { api: Api; children: (signOut: () => void) => ReactNode }) {
  const [screen, setScreen] = useState<Screen>({ kind: "loading" });
  // A token is redeemed once: not again under StrictMode's second mount, nor for a new api.
  const started = useRef(false);

  useEffect(() => {
    if (started.current) return;
    started.current = true;
    const token = tokenFrom(window.location.hash);
    if (token !== null) window.history.replaceState(null, "", window.location.pathname + window.location.search);
    void (async () => {
      const signedIn = await readSession(api);
      if (signedIn !== false) return setScreen({ kind: "page" });
      if (token === null) return setScreen({ kind: "sign-in" });
      setScreen((await signInWithToken(token, api)) ? { kind: "page" } : { kind: "sign-in", notice: TOKEN_REFUSED });
    })();
  }, [api]);

  // Only a server that says the session is gone ends the page: a live session would come back on the next reload.
  const signOut = useCallback(() => {
    void readSession(api).then((signedIn) => {
      if (signedIn === false) setScreen({ kind: "sign-in" });
    });
  }, [api]);

  if (screen.kind === "loading") {
    return (
      <div className="app">
        <p className="notice">Connecting…</p>
      </div>
    );
  }
  if (screen.kind === "sign-in") return <NoPassword notice={screen.notice} />;
  return children(signOut);
}
