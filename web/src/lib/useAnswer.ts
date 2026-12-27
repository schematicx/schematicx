import { useCallback, useEffect, useState } from "react";

/** How often a page asks the server again while its live stream is down or the server can't be reached. */
export const POLL_INTERVAL_MS = 5000;

/** Where a page's first answer stands: not come yet, come, or refused, unreadable or unreachable on the last try. */
export type LoadState = "loading" | "loaded" | "failed";

// Answers `load`, asking again every POLL_INTERVAL_MS while the server can't be reached or gives no usable answer, and
// with `poll` also after each usable answer; the last usable answer stays meanwhile. `reload` asks once more.
export function useAnswer<R extends { kind: string }>(load: () => Promise<R>, { poll = false } = {}) {
  const [answer, setAnswer] = useState<Exclude<R, { kind: "offline" }>>();
  const [offline, setOffline] = useState(false);
  const [round, setRound] = useState(0);
  useEffect(() => {
    let active = true;
    let retry: ReturnType<typeof setTimeout> | undefined;
    const tryLater = () => {
      setOffline(true);
      retry = setTimeout(attempt, POLL_INTERVAL_MS);
    };
    const attempt = () =>
      void load().then(
        (result) => {
          if (!active) return;
          if (result.kind === "offline") {
            tryLater();
            return;
          }
          setOffline(false);
          // oxlint-disable-next-line typescript/no-unsafe-type-assertion -- TS cannot narrow generic R
          setAnswer(result as Exclude<R, { kind: "offline" }>);
          if (poll) retry = setTimeout(attempt, POLL_INTERVAL_MS);
        },
        () => active && tryLater(),
      );
    attempt();
    return () => {
      active = false;
      clearTimeout(retry);
    };
  }, [load, round, poll]);
  const reload = useCallback(() => setRound((r) => r + 1), []);
  return { answer, offline, reload };
}

