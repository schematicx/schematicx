import { useEffect, useState, type ReactNode } from "react";

/** How long a page waits for its data before it says it is loading, so a quick answer never flashes the message. */
export const LOADING_DELAY_MS = 1000;

export type WaitingState = "loading" | "failed";

/**
 * A page that has no data yet: after LOADING_DELAY_MS that it is loading, or at once that it can't load. `top` is the
 * page's own top bar or breadcrumb, for pages whose title the app's top bar does not draw.
 */
export function PageWaiting({ state, top = null }: { state: WaitingState; top?: ReactNode }) {
  const [late, setLate] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => setLate(true), LOADING_DELAY_MS);
    return () => clearTimeout(timer);
  }, []);
  if (state === "loading" && !late) return null;
  return (
    <>
      {top}
      {state === "loading" ? (
        <div className="empty page-waiting" role="status" data-testid="page-loading">
          <span className="empty-title">Loading…</span>
        </div>
      ) : (
        <div className="empty page-waiting" role="status" data-testid="page-failed">
          <span className="empty-title">Can't load this page.</span>
          <span className="empty-text">Trying again every few seconds.</span>
        </div>
      )}
    </>
  );
}
