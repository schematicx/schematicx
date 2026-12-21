import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { useStickyScroll } from "./useStickyScroll";

afterEach(cleanup);

function Scroller({ lines, initialOffset }: { lines: number; initialOffset?: number | undefined }) {
  const { ref, onScroll, atBottom, jumpToLatest } = useStickyScroll<HTMLDivElement>(lines, initialOffset);
  return (
    <>
      <div ref={ref} onScroll={onScroll} data-testid="scroller" />
      {!atBottom && <button type="button" data-testid="latest" onClick={jumpToLatest} />}
    </>
  );
}

// jsdom has no layout, so the scroller's size is given by hand: `height` px of content in a 100 px window.
function sized(el: HTMLElement, height: number) {
  Object.defineProperty(el, "scrollHeight", { configurable: true, value: height });
  Object.defineProperty(el, "clientHeight", { configurable: true, value: 100 });
}

function renderScroller(initialOffset?: number) {
  const view = render(<Scroller lines={1} initialOffset={initialOffset} />);
  const scroller = screen.getByTestId("scroller");
  sized(scroller, 1000);
  return { scroller, grow: (lines: number) => view.rerender(<Scroller lines={lines} initialOffset={initialOffset} />) };
}

test("Given a scroller at the bottom When the content grows Then it follows to the new bottom", () => {
  // Given
  const { scroller, grow } = renderScroller();

  // When
  sized(scroller, 1500);
  grow(2);

  // Then
  expect(scroller.scrollTop).toBe(1500);
  expect(screen.queryByTestId("latest")).toBeNull();
});

test("Given a reader who scrolled up When the content grows Then the scroller stays put and offers Latest", () => {
  // Given
  const { scroller, grow } = renderScroller();
  scroller.scrollTop = 200;
  fireEvent.scroll(scroller);

  // When
  sized(scroller, 1500);
  grow(2);

  // Then
  expect(scroller.scrollTop).toBe(200);
  expect(screen.getByTestId("latest")).toBeTruthy();
});

test("Given a reader who scrolled up When Latest is clicked Then it jumps to the bottom and hides Latest", () => {
  // Given
  const { scroller } = renderScroller();
  scroller.scrollTop = 200;
  fireEvent.scroll(scroller);

  // When
  fireEvent.click(screen.getByTestId("latest"));

  // Then
  expect(scroller.scrollTop).toBe(1000);
  expect(screen.queryByTestId("latest")).toBeNull();
});

test("Given an initial offset When the content grows Then the scroller keeps the offset instead of following", () => {
  // Given
  const { scroller, grow } = renderScroller(520);

  // When
  sized(scroller, 1500);
  grow(2);

  // Then
  expect(scroller.scrollTop).toBe(520);
  expect(screen.getByTestId("latest")).toBeTruthy();
});

test("Given an initial offset moved by a font swap When the fonts finish loading Then the offset is set again", async () => {
  // Given
  let fontsLoaded = () => {};
  const ready = new Promise<void>((resolve) => (fontsLoaded = resolve));
  Object.defineProperty(document, "fonts", { configurable: true, value: { ready } });
  const { scroller } = renderScroller(520);
  scroller.scrollTop = 531;

  // When
  fontsLoaded();
  await act(() => ready);

  // Then
  expect(scroller.scrollTop).toBe(520);
  Reflect.deleteProperty(document, "fonts");
});
