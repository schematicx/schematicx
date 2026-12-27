import { createContext, useContext, useEffect, useState, type ReactNode } from "react";

/** How long a page waits for its data before it says it is loading, so a quick answer never flashes the message. */
export const LOADING_DELAY_MS = 1000;

export type WaitingState = "loading" | "failed";

// Whether the loading delay has passed for the WaitingClock around, or null without one.
const WaitedLong = createContext<boolean | null>(null);

function useLoadingDelay(): boolean {
  const [late, setLate] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => setLate(true), LOADING_DELAY_MS);
    return () => clearTimeout(timer);
  }, []);
  return late;
}

/**
 * Starts the loading delay once for every PageWaiting inside it, so a page that hands its waiting from one component
 * to the next, as each of its requests answers, keeps the time it has already waited. A new `key` starts it afresh.
 */
export function WaitingClock({ children }: { children: ReactNode }) {
  return <WaitedLong.Provider value={useLoadingDelay()}>{children}</WaitedLong.Provider>;
}

/**
 * A page that has no data yet: after LOADING_DELAY_MS that it is loading, or at once that it can't load. `top` is the
 * page's own top bar or breadcrumb, for pages whose title the app's top bar does not draw.
 */
export function PageWaiting({ state, top = null }: { state: WaitingState; top?: ReactNode }) {
  const clock = useContext(WaitedLong);
  const own = useLoadingDelay();
  const late = clock ?? own;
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
