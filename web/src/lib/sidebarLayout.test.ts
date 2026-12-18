import { renderHook, act } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { clampWidth, DEFAULT_WIDTH, NARROW_BREAKPOINT, useNarrowViewport, useSidebarLayout } from "./sidebarLayout";

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

// A media query list for the narrow-viewport query whose `matches` a test flips, dispatching `change` as a browser does.
function stubNarrowQuery(narrow: boolean) {
  const query = Object.assign(new EventTarget(), { matches: narrow, media: "(max-width: 767.98px)", onchange: null });
  const listening = new Set<EventListenerOrEventListenerObject>();
  const add = query.addEventListener.bind(query);
  const remove = query.removeEventListener.bind(query);
  query.addEventListener = (type: string, listener: EventListenerOrEventListenerObject | null) => {
    if (listener) listening.add(listener);
    add(type, listener);
  };
  query.removeEventListener = (type: string, listener: EventListenerOrEventListenerObject | null) => {
    if (listener) listening.delete(listener);
    remove(type, listener);
  };
  const asked: string[] = [];
  vi.spyOn(window, "matchMedia").mockImplementation((media: string) => {
    asked.push(media);
    return (media === query.media ? query : Object.assign(new EventTarget(), { matches: false, media, onchange: null })) as unknown as MediaQueryList;
  });
  const flip = (next: boolean) => {
    query.matches = next;
    query.dispatchEvent(new Event("change"));
  };
  return { asked, flip, listening };
}

describe("clampWidth", () => {
  it.each([
    [100, 180],
    [180, 180],
    [300, 300],
    [440, 440],
    [900, 440],
  ])("Given %i When clamping Then %i", (given, expected) => {
    expect(clampWidth(given)).toBe(expected);
  });
});

describe("useSidebarLayout", () => {
  it("Given nothing stored When read Then the width is 304 and the sidebar is open", () => {
    // When
    const { result } = renderHook(() => useSidebarLayout());

    // Then
    expect(result.current.width).toBe(DEFAULT_WIDTH);
    expect(result.current.collapsed).toBe(false);
  });

  it("Given a drag in progress When resizing Then the width follows clamped and nothing is saved until it is committed", () => {
    // Given
    const { result } = renderHook(() => useSidebarLayout());

    // When
    act(() => result.current.resize(900));

    // Then
    expect(result.current.width).toBe(440);
    expect(localStorage.getItem("factorySideW3")).toBeNull();
  });

  it("Given a committed width When the page reloads Then the width is restored", () => {
    // Given
    const first = renderHook(() => useSidebarLayout());
    act(() => first.result.current.commitWidth(250));
    first.unmount();

    // When
    const { result } = renderHook(() => useSidebarLayout());

    // Then
    expect(result.current.width).toBe(250);
  });

  it("Given a changed width When resetting Then it is 304, stored as 304, and survives a reload", () => {
    // Given
    const first = renderHook(() => useSidebarLayout());
    act(() => first.result.current.commitWidth(250));

    // When
    act(() => first.result.current.resetWidth());
    first.unmount();

    // Then
    expect(localStorage.getItem("factorySideW3")).toBe("304");
    expect(renderHook(() => useSidebarLayout()).result.current.width).toBe(304);
  });

  it.each([["abc"], [""], ["NaN"]])("Given %j stored as the width When read Then the default applies", (raw) => {
    // Given
    localStorage.setItem("factorySideW3", raw);

    // When
    const { result } = renderHook(() => useSidebarLayout());

    // Then
    expect(result.current.width).toBe(304);
  });

  it("Given a stored width outside the range When read Then it is clamped", () => {
    // Given
    localStorage.setItem("factorySideW3", "9000");

    // When
    const { result } = renderHook(() => useSidebarLayout());

    // Then
    expect(result.current.width).toBe(440);
  });

  it("Given the sidebar is collapsed When the page reloads Then it is still collapsed, and expanding is stored too", () => {
    // Given
    const first = renderHook(() => useSidebarLayout());
    act(() => first.result.current.setCollapsed(true));
    first.unmount();

    // When
    const second = renderHook(() => useSidebarLayout());
    const collapsed = second.result.current.collapsed;
    act(() => second.result.current.setCollapsed(false));

    // Then
    expect(collapsed).toBe(true);
    expect(localStorage.getItem("factorySideC")).toBe("0");
  });

  it("Given storage that throws When used Then the layout still works for the session", () => {
    // Given
    const original = Storage.prototype.setItem;
    Storage.prototype.setItem = () => {
      throw new Error("blocked");
    };
    try {
      const { result } = renderHook(() => useSidebarLayout());

      // When
      act(() => result.current.setCollapsed(true));

      // Then
      expect(result.current.collapsed).toBe(true);
    } finally {
      Storage.prototype.setItem = original;
    }
  });
});

describe("useNarrowViewport", () => {
  it("Given the 768px breakpoint When the query is built Then it matches widths below 768px only", () => {
    // Given
    const { asked } = stubNarrowQuery(false);

    // When
    renderHook(() => useNarrowViewport());

    // Then
    expect(NARROW_BREAKPOINT).toBe(768);
    expect(asked).toContain("(max-width: 767.98px)");
  });

  it.each([
    [true, true],
    [false, false],
  ])("Given the narrow query matches=%s When read Then narrow is %s", (matches, expected) => {
    // Given
    stubNarrowQuery(matches);

    // When
    const { result } = renderHook(() => useNarrowViewport());

    // Then
    expect(result.current).toBe(expected);
  });

  it("Given a wide viewport When it narrows and widens again Then narrow follows each change", () => {
    // Given
    const { flip } = stubNarrowQuery(false);
    const { result } = renderHook(() => useNarrowViewport());

    // When
    act(() => flip(true));
    const whileNarrow = result.current;
    act(() => flip(false));

    // Then
    expect(whileNarrow).toBe(true);
    expect(result.current).toBe(false);
  });

  it("Given a mounted hook listening to the query When it unmounts Then no listener is left on the query", () => {
    // Given
    const { listening } = stubNarrowQuery(false);
    const { unmount } = renderHook(() => useNarrowViewport());
    expect(listening.size).toBe(1);

    // When
    unmount();

    // Then
    expect(listening.size).toBe(0);
  });

  it("Given a stored layout When the viewport narrows and widens Then nothing is written to storage", () => {
    // Given
    const { flip } = stubNarrowQuery(false);
    const setItem = vi.spyOn(Storage.prototype, "setItem");
    renderHook(() => useNarrowViewport());

    // When
    act(() => flip(true));
    act(() => flip(false));

    // Then
    expect(setItem).not.toHaveBeenCalled();
  });
});
