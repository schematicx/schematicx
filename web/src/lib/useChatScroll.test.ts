import { act, renderHook } from "@testing-library/react";
import type { KeyboardEvent, PointerEvent, WheelEvent } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useChatScroll } from "./useChatScroll";

let frames: Map<number, FrameRequestCallback>;
let nextFrame: number;
let cancelled: number[];

beforeEach(() => {
  frames = new Map();
  nextFrame = 1;
  cancelled = [];
  vi.stubGlobal("requestAnimationFrame", (callback: FrameRequestCallback) => {
    frames.set(nextFrame, callback);
    return nextFrame++;
  });
  vi.stubGlobal("cancelAnimationFrame", (id: number) => {
    cancelled.push(id);
    frames.delete(id);
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
});

const runNextFrame = () => {
  const [id, callback] = [...frames.entries()][0]!;
  frames.delete(id);
  act(() => callback(0));
};

const makeBox = ({ scrollHeight = 1000, clientHeight = 100, clientWidth = 300, scrollTop = 900 } = {}) => {
  const el = document.createElement("div");
  Object.defineProperties(el, {
    scrollHeight: { value: scrollHeight, writable: true, configurable: true },
    clientHeight: { value: clientHeight, configurable: true },
    clientWidth: { value: clientWidth, configurable: true },
    scrollTop: { value: scrollTop, writable: true, configurable: true },
  });
  return el;
};

const setup = (box = makeBox()) => {
  const hook = renderHook(() => useChatScroll());
  hook.result.current.box.current = box;
  return { ...hook, box };
};

// React's synthetic events cannot be built outside React; the handlers read only the fields given here.
// oxlint-disable-next-line typescript/no-unsafe-type-assertion -- a partial stand-in for a synthetic event
const syntheticEvent = <E>(fields: Partial<Record<keyof E, unknown>>): E => fields as E;
const wheel = (deltaY: number) => syntheticEvent<WheelEvent>({ deltaY });
const key = (name: string) => syntheticEvent<KeyboardEvent>({ key: name });
const pointer = (target: EventTarget, offsetX: number) => syntheticEvent<PointerEvent<HTMLDivElement>>({ target, nativeEvent: { offsetX } });

const appendContent = (hook: ReturnType<typeof setup>, extra = 1000) => {
  (hook.box as { scrollHeight: number }).scrollHeight += extra;
  act(() => hook.result.current.follow());
};

describe("unpinning by reader input", () => {
  it("Given a pinned box When the reader wheels up and content is appended Then scrollTop is unchanged and the jump button shows", () => {
    // Given
    const hook = setup();

    // When
    act(() => hook.result.current.handlers.onWheel(wheel(-10)));
    appendContent(hook);

    // Then
    expect(hook.box.scrollTop).toBe(900);
    expect(frames.size).toBe(0);
    expect(hook.result.current.showJump).toBe(true);
  });

  it("Given a pinned box When the reader wheels down and content is appended Then the box keeps following", () => {
    // Given
    const hook = setup();

    // When
    act(() => hook.result.current.handlers.onWheel(wheel(10)));
    appendContent(hook);

    // Then
    expect(hook.box.scrollTop).toBeGreaterThan(900);
    expect(hook.result.current.showJump).toBe(false);
  });

  it("Given a pinned box When the wheel reports zero movement and content is appended Then the box keeps following", () => {
    // Given
    const hook = setup();

    // When
    act(() => hook.result.current.handlers.onWheel(wheel(0)));
    appendContent(hook);

    // Then
    expect(hook.box.scrollTop).toBeGreaterThan(900);
  });

  it("Given a pinned box When the reader touch-moves and content is appended Then scrollTop is unchanged and the jump button shows", () => {
    // Given
    const hook = setup();

    // When
    act(() => hook.result.current.handlers.onTouchMove());
    appendContent(hook);

    // Then
    expect(hook.box.scrollTop).toBe(900);
    expect(hook.result.current.showJump).toBe(true);
  });

  it.each(["ArrowUp", "PageUp", "Home"])(
    "Given a pinned box When the reader presses %s and content is appended Then scrollTop is unchanged",
    (name) => {
      // Given
      const hook = setup();

      // When
      act(() => hook.result.current.handlers.onKeyDown(key(name)));
      appendContent(hook);

      // Then
      expect(hook.box.scrollTop).toBe(900);
      expect(hook.result.current.showJump).toBe(true);
    },
  );

  it.each(["ArrowDown", "PageDown", "a"])(
    "Given a pinned box When the reader presses %s and content is appended Then the box keeps following",
    (name) => {
      // Given
      const hook = setup();

      // When
      act(() => hook.result.current.handlers.onKeyDown(key(name)));
      appendContent(hook);

      // Then
      expect(hook.box.scrollTop).toBeGreaterThan(900);
    },
  );
});

describe("onPointerDown", () => {
  it("Given a pinned box When the reader presses on the scrollbar and content is appended Then scrollTop is unchanged", () => {
    // Given
    const hook = setup();

    // When
    act(() => hook.result.current.handlers.onPointerDown(pointer(hook.box, 310)));
    appendContent(hook);

    // Then
    expect(hook.box.scrollTop).toBe(900);
    expect(hook.result.current.showJump).toBe(true);
  });

  it("Given a pinned box When the reader presses inside the content area and content is appended Then the box keeps following", () => {
    // Given
    const hook = setup();

    // When
    act(() => hook.result.current.handlers.onPointerDown(pointer(hook.box, 100)));
    appendContent(hook);

    // Then
    expect(hook.box.scrollTop).toBeGreaterThan(900);
  });

  it("Given a pinned box When the reader presses a child element and content is appended Then the box keeps following", () => {
    // Given
    const hook = setup();
    const child = document.createElement("span");
    hook.box.appendChild(child);

    // When
    act(() => hook.result.current.handlers.onPointerDown(pointer(child, 310)));
    appendContent(hook);

    // Then
    expect(hook.box.scrollTop).toBeGreaterThan(900);
  });
});

describe("onScroll", () => {
  const unpinnedWithJump = () => {
    const hook = setup();
    act(() => hook.result.current.handlers.onWheel(wheel(-10)));
    appendContent(hook);
    return hook;
  };

  it("Given an unpinned box with the jump button When the reader scrolls to within 6px of the bottom Then the button hides and following resumes", () => {
    // Given
    const hook = unpinnedWithJump();

    // When
    hook.box.scrollTop = 2000 - 100 - 6;
    act(() => hook.result.current.handlers.onScroll());
    const restedAt = hook.box.scrollTop;
    appendContent(hook);

    // Then
    expect(hook.result.current.showJump).toBe(false);
    expect(hook.box.scrollTop).toBeGreaterThan(restedAt);
  });

  it("Given an unpinned box with the jump button When the reader scrolls but stays 7px from the bottom Then the button stays and nothing follows", () => {
    // Given
    const hook = unpinnedWithJump();

    // When
    hook.box.scrollTop = 2000 - 100 - 7;
    act(() => hook.result.current.handlers.onScroll());
    appendContent(hook);

    // Then
    expect(hook.result.current.showJump).toBe(true);
    expect(hook.box.scrollTop).toBe(1893);
  });
});

describe("follow", () => {
  it("Given a pinned box above its bottom When follow is called Then it eases toward the bottom and schedules a frame", () => {
    // Given
    const hook = setup(makeBox({ scrollHeight: 1100, scrollTop: 0 }));

    // When
    act(() => hook.result.current.follow());

    // Then
    expect(hook.box.scrollTop).toBe(100);
    expect(frames.size).toBe(1);
  });

  it("Given an unpinned box more than 60px from the bottom When follow is called Then the jump button shows", () => {
    // Given
    const hook = setup(makeBox({ scrollHeight: 1000, scrollTop: 839 }));
    act(() => hook.result.current.handlers.onTouchMove());

    // When
    act(() => hook.result.current.follow());

    // Then
    expect(hook.result.current.showJump).toBe(true);
  });

  it("Given an unpinned box exactly 60px from the bottom When follow is called Then nothing shows and nothing scrolls", () => {
    // Given
    const hook = setup(makeBox({ scrollHeight: 1000, scrollTop: 840 }));
    act(() => hook.result.current.handlers.onTouchMove());

    // When
    act(() => hook.result.current.follow());

    // Then
    expect(hook.result.current.showJump).toBe(false);
    expect(hook.box.scrollTop).toBe(840);
    expect(frames.size).toBe(0);
  });

  it("Given no box element When follow is called Then nothing is scheduled and nothing shows", () => {
    // Given
    const hook = renderHook(() => useChatScroll());

    // When
    act(() => hook.result.current.follow());

    // Then
    expect(frames.size).toBe(0);
    expect(hook.result.current.showJump).toBe(false);
  });
});

describe("jumpToLatest", () => {
  it("Given an unpinned box with the jump button When jumpToLatest is called Then the button hides and the box scrolls toward the bottom", () => {
    // Given
    const hook = setup(makeBox({ scrollHeight: 1100, scrollTop: 0 }));
    act(() => hook.result.current.handlers.onWheel(wheel(-1)));
    act(() => hook.result.current.follow());
    expect(hook.result.current.showJump).toBe(true);

    // When
    act(() => hook.result.current.jumpToLatest());

    // Then
    expect(hook.result.current.showJump).toBe(false);
    expect(hook.box.scrollTop).toBe(100);
    expect(frames.size).toBe(1);
  });

  it("Given a box after jumpToLatest reached the bottom When content is appended Then the box follows again", () => {
    // Given
    const hook = setup(makeBox({ scrollHeight: 1000, scrollTop: 0 }));
    act(() => hook.result.current.handlers.onTouchMove());
    act(() => hook.result.current.jumpToLatest());
    while (frames.size > 0) runNextFrame();
    const atBottom = hook.box.scrollTop;

    // When
    appendContent(hook);

    // Then
    expect(hook.box.scrollTop).toBeGreaterThan(atBottom);
  });
});

describe("pin", () => {
  it("Given an unpinned box with the jump button When pin is called Then scrollTop is at the bottom at once and the button hides", () => {
    // Given
    const hook = setup(makeBox({ scrollHeight: 1000, scrollTop: 0 }));
    act(() => hook.result.current.handlers.onTouchMove());
    act(() => hook.result.current.follow());
    expect(hook.result.current.showJump).toBe(true);

    // When
    act(() => hook.result.current.pin());

    // Then
    expect(hook.box.scrollTop).toBe(1000);
    expect(hook.result.current.showJump).toBe(false);
    expect(frames.size).toBe(0);
  });

  it("Given an unpinned box When pin is called and content is appended Then the box keeps following", () => {
    // Given
    const hook = setup();
    act(() => hook.result.current.handlers.onTouchMove());
    act(() => hook.result.current.pin());

    // When
    appendContent(hook);

    // Then
    expect(hook.box.scrollTop).toBeGreaterThan(1000);
  });

  it("Given no box element When pin is called Then it does not throw", () => {
    // Given
    const hook = renderHook(() => useChatScroll());

    // When
    const pinning = () => act(() => hook.result.current.pin());

    // Then
    expect(pinning).not.toThrow();
  });
});

describe("animation loop", () => {
  it("Given a box far from the bottom When frames run Then each step moves closer without overshooting and the loop ends at the bottom", () => {
    // Given
    const hook = setup(makeBox({ scrollHeight: 1100, scrollTop: 0 }));
    act(() => hook.result.current.follow());
    const positions = [hook.box.scrollTop];

    // When
    while (frames.size > 0) {
      runNextFrame();
      positions.push(hook.box.scrollTop);
    }

    // Then
    expect(positions[1]).toBeGreaterThan(positions[0]!);
    expect(positions.every((p, i) => i === 0 || p >= positions[i - 1]!)).toBe(true);
    expect(Math.max(...positions)).toBe(1000);
    expect(hook.box.scrollTop).toBe(1000);
  });

  it("Given a box within 1px of the bottom When follow is called Then it snaps to the bottom and schedules no frame", () => {
    // Given
    const hook = setup(makeBox({ scrollHeight: 1000, scrollTop: 899.5 }));

    // When
    act(() => hook.result.current.follow());

    // Then
    expect(hook.box.scrollTop).toBe(900);
    expect(frames.size).toBe(0);
  });

  it("Given a pending frame and no box element When the frame runs Then nothing is scheduled", () => {
    // Given
    const hook = setup(makeBox({ scrollHeight: 1100, scrollTop: 0 }));
    act(() => hook.result.current.follow());
    hook.result.current.box.current = null;

    // When
    runNextFrame();

    // Then
    expect(frames.size).toBe(0);
  });

  it("Given a pending frame and a reader who has since scrolled up When the frame runs Then the box stays where it is", () => {
    // Given
    const hook = setup(makeBox({ scrollHeight: 1100, scrollTop: 0 }));
    act(() => hook.result.current.follow());
    const stoppedAt = hook.box.scrollTop;
    act(() => hook.result.current.handlers.onWheel(wheel(-5)));

    // When
    runNextFrame();

    // Then
    expect(hook.box.scrollTop).toBe(stoppedAt);
    expect(frames.size).toBe(0);
  });
});

describe("unmount", () => {
  it("Given a pending animation frame When the component unmounts Then the frame is cancelled", () => {
    // Given
    const hook = setup(makeBox({ scrollHeight: 1100, scrollTop: 0 }));
    act(() => hook.result.current.follow());
    const pending = [...frames.keys()][0];

    // When
    hook.unmount();

    // Then
    expect(cancelled).toEqual([pending]);
  });

  it("Given no pending animation frame When the component unmounts Then nothing is cancelled", () => {
    // Given
    const hook = setup();

    // When
    hook.unmount();

    // Then
    expect(cancelled).toEqual([]);
  });
});
