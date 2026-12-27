import { useEffect, useState } from "react";

const isVisible = () => document.visibilityState === "visible";

/** Whether the page is shown: false while its tab is in the background or its window is minimised. */
export function usePageVisible(): boolean {
  const [visible, setVisible] = useState(isVisible);

  useEffect(() => {
    const onVisibility = () => setVisible(isVisible());
    onVisibility();
    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, []);

  return visible;
}
