import { useEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import type { Api, OAuthRequestResult } from "../api";
import { AllowCard, type AllowAnswer } from "./AllowCard";

export interface AllowPageProps {
  api: Api;
  /** The authorization request's id, from `#allow/request=<id>`; none shows the invalid page. */
  request: string | undefined;
  /** Sends the browser to the client's redirect URL with the answer. */
  redirect: (url: string) => void;
  /** Sends the owner to sign in again, for a session the server no longer accepts. */
  onSignedOut: () => void;
}

function AllowMain({ children }: { children: ReactNode }) {
  return <main className="token-page allow-page">{children}</main>;
}

/** The Allow page of a live authorization request: loads it, posts the owner's answer, then follows its redirect. */
export function AllowPage({ api, request, redirect, onSignedOut }: AllowPageProps) {
  const [loaded, setLoaded] = useState<OAuthRequestResult | null>(request === undefined ? { kind: "gone" } : null);
  const [now] = useState(() => Date.now());
  const [gone, setGone] = useState(false);
  const [problem, setProblem] = useState<string | null>(null);
  const shown = useRef(true);

  useEffect(() => {
    shown.current = true;
    return () => {
      shown.current = false;
    };
  }, []);

  useEffect(() => {
    if (request === undefined) return;
    let current = true;
    void api
      .getOAuthRequest(request)
      .catch((): OAuthRequestResult => ({ kind: "offline" }))
      .then((result) => current && setLoaded(result));
    return () => {
      current = false;
    };
  }, [api, request]);

  useEffect(() => {
    if (loaded?.kind === "signed-out") onSignedOut();
  }, [loaded, onSignedOut]);

  if (loaded === null || loaded.kind === "signed-out") return null;
  if (loaded.kind === "offline") {
    return (
      <AllowMain>
        <p className="allow-hint allow-center" role="alert">
          The factory could not be reached. Reload to try again.
        </p>
      </AllowMain>
    );
  }
  const app = loaded.kind === "ok" ? loaded.request.appName : "the app";
  if (loaded.kind === "gone" || gone) {
    return (
      <AllowMain>
        <AllowCard state="invalid" app={app} redirect="" defaultName="" now={now} />
      </AllowMain>
    );
  }

  const answer = async (choice: AllowAnswer): Promise<boolean> => {
    setProblem(null);
    const result = await api.answerOAuthRequest(request!, choice).catch(() => ({ kind: "offline" }) as const);
    // An answer for a request this page no longer shows must not move the owner off the page now shown.
    if (!shown.current) return false;
    if (result.kind === "signed-out") onSignedOut();
    if (result.kind === "gone") setGone(true);
    if (result.kind === "refused") setProblem(result.reason);
    if (result.kind === "offline") setProblem("The factory could not be reached. Try again.");
    if (result.kind !== "ok") return false;
    redirect(result.redirect);
    return true;
  };

  return (
    <AllowMain>
      <AllowCard app={app} redirect={loaded.request.redirectUri} defaultName={app} now={now} onAnswer={answer} />
      {problem !== null && (
        <p className="allow-hint allow-center" role="alert" data-testid="allow-problem">
          {problem}
        </p>
      )}
    </AllowMain>
  );
}
