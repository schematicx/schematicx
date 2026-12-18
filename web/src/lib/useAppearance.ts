import { useSyncExternalStore } from "react";
import { type Appearance, pageTheme } from "./theme";

// For the account menu: the current appearance and the setter that applies and saves a new one.
export function useAppearance(): [Appearance, (appearance: Appearance) => void] {
  const theme = pageTheme();
  const appearance = useSyncExternalStore(
    (listener) => theme.subscribe(listener),
    () => theme.appearance,
  );
  return [appearance, (next) => theme.set(next)];
}
