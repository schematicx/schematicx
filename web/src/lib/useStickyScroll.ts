import { useCallback, useLayoutEffect, useRef, useState } from "react";

// Within this many pixels of the bottom counts as at the bottom, so subpixel layout doesn't stop the following.
const BOTTOM_SLACK_PX = 4;

function isAtBottom(el: HTMLElement): boolean {
  return el.scrollHeight - el.scrollTop - el.clientHeight <= BOTTOM_SLACK_PX;
}

/**
 * Moves a scroller to its bottom each time `content` grows, until the reader scrolls away from the bottom; scrolling
 * back down or `jumpToLatest` follows again. `atBottom` is false while the reader is away. The first content is shown
 * from the top, or from `initialOffset` without following.
 */
export function useStickyScroll<T extends HTMLElement>(content: unknown, initialOffset?: number) {
  const ref = useRef<T>(null);
  const following = useRef(initialOffset === undefined);
  const [atBottom, setAtBottom] = useState(true);

  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || initialOffset === undefined) return;
    const apply = () => {
      el.scrollTop = initialOffset;
      setAtBottom(isAtBottom(el));
    };
    apply();
    following.current = false;
    // Fonts swapping in after the first layout move the offset through scroll anchoring, so set it again once they're in.
    let active = true;
    // oxlint-disable-next-line typescript/no-unnecessary-condition -- jsdom has no document.fonts
    void document.fonts?.ready.then(() => {
      if (active) apply();
    });
    return () => {
      active = false;
    };
  }, [initialOffset]);

  const shown = useRef(content);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || shown.current === content) return;
    shown.current = content;
    if (following.current) el.scrollTop = el.scrollHeight;
    else setAtBottom(isAtBottom(el));
  }, [content]);

  const onScroll = useCallback(() => {
    const el = ref.current;
    if (!el) return;
    const bottom = isAtBottom(el);
    following.current = bottom;
    setAtBottom(bottom);
  }, []);

  const jumpToLatest = useCallback(() => {
    const el = ref.current;
    if (!el) return;
    el.scrollTop = el.scrollHeight;
    following.current = true;
    setAtBottom(true);
  }, []);

  return { ref, onScroll, atBottom, jumpToLatest };
}
