import { useEffect, useRef, useState } from "react";
import type { Snapshot } from "../types";
import { browserStream, followFactory, type StreamFactory } from "./feed";

type Snapshots = Record<string, Snapshot>;

// The latest snapshot of every factory in `keys`, by key. The selected factory's snapshot comes from the page's own feed
// (`current`), so no second stream opens for it; the others are followed here and kept when the selection moves.
// A signed-out session is reported by the page's own feed, so it is ignored here.
export function useFactorySnapshots(
  keys: string[],
  selected: string | null,
  current: Snapshot | null,
  open: StreamFactory = browserStream,
  fetcher: typeof fetch = fetch,
): Snapshots {
  const [others, setOthers] = useState<Snapshots>({});
  const factory = useRef(open);
  const probe = useRef(fetcher);
  const followed = keys.filter((key) => key !== selected);
  const followedKey = followed.join("\n");

  useEffect(() => {
    const stops = followed.map((key) =>
      followFactory(key, factory.current, probe.current, {
        onSnapshot: (snapshot) => setOthers((all) => ({ ...all, [key]: snapshot })),
        onSignedOut: () => undefined,
      }),
    );
    return () => stops.forEach((stop) => stop());
  }, [followedKey]);

  useEffect(() => {
    if (selected !== null && current !== null) setOthers((all) => (all[selected] === current ? all : { ...all, [selected]: current }));
  }, [selected, current]);

  return selected !== null && current !== null ? { ...others, [selected]: current } : others;
}
