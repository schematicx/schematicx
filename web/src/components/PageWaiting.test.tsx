import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { LOADING_DELAY_MS, PageWaiting } from "./PageWaiting";

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

describe("PageWaiting", () => {
  it("Given a loading page When less than the delay has passed Then nothing shows, not even its top", () => {
    // Given a loading page with a top bar
    render(<PageWaiting state="loading" top={<h1>Inbox</h1>} />);

    // When just under the delay passes
    act(() => {
      vi.advanceTimersByTime(LOADING_DELAY_MS - 1);
    });

    // Then neither the message nor the top shows
    expect(screen.queryByRole("status")).toBeNull();
    expect(screen.queryByText("Inbox")).toBeNull();
  });

  it("Given a loading page When the delay has passed Then it says it is loading under its top", () => {
    // Given a loading page with a top bar
    render(<PageWaiting state="loading" top={<h1>Inbox</h1>} />);

    // When the delay passes
    act(() => {
      vi.advanceTimersByTime(LOADING_DELAY_MS);
    });

    // Then the loading message and the top show
    expect(screen.getByRole("status").textContent).toBe("Loading…");
    expect(screen.getByText("Inbox")).toBeTruthy();
  });

  it("Given a page that failed to load When it renders Then it says at once that it can't load and retries", () => {
    // Given a page whose load failed
    // When it renders, before any time passes
    render(<PageWaiting state="failed" />);

    // Then the can't-load message shows
    expect(screen.getByRole("status").textContent).toBe("Can't load this page.Trying again every few seconds.");
  });

  it("Given a loading page When it unmounts before the delay Then its timer is cleared", () => {
    // Given a loading page
    const { unmount } = render(<PageWaiting state="loading" />);

    // When it unmounts before the delay
    unmount();

    // Then no timer is left
    expect(vi.getTimerCount()).toBe(0);
  });
});
