import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { followTheme } from "./theme";

type Listener = (event: MediaQueryListEvent) => void;

function stubSystem(prefersLight: boolean) {
  const listeners: Listener[] = [];
  const query = {
    matches: prefersLight,
    media: "(prefers-color-scheme: light)",
    addEventListener: (_type: string, listener: Listener) => listeners.push(listener),
    removeEventListener: (_type: string, listener: Listener) => listeners.splice(listeners.indexOf(listener), 1),
  };
  window.matchMedia = ((media: string) =>
    media === "(prefers-color-scheme: light)"
      ? query
      : { matches: false, media, addEventListener() {}, removeEventListener() {} }) as unknown as typeof window.matchMedia;
  return {
    change(light: boolean) {
      query.matches = light;
      for (const listener of listeners) listener({ matches: light } as MediaQueryListEvent);
    },
  };
}

const originalMatchMedia = window.matchMedia;
let stop: (() => void) | undefined;

beforeEach(() => {
  localStorage.clear();
  delete document.documentElement.dataset.theme;
});

afterEach(() => {
  stop?.();
  stop = undefined;
  window.matchMedia = originalMatchMedia;
});

describe("followTheme", () => {
  it("sets the light theme when light is stored", () => {
    // Given a stored light choice and a system that prefers dark
    stubSystem(false);
    localStorage.setItem("appearance", "light");

    // When the theme starts
    stop = followTheme();

    // Then the page is light
    expect(document.documentElement.dataset.theme).toBe("light");
  });

  it("follows a system that prefers light when nothing is stored", () => {
    // Given no stored choice and a system that prefers light
    stubSystem(true);

    // When the theme starts
    stop = followTheme();

    // Then the page is light
    expect(document.documentElement.dataset.theme).toBe("light");
  });

  it("keeps a stored dark choice over a system that prefers light", () => {
    // Given a stored dark choice and a system that prefers light
    stubSystem(true);
    localStorage.setItem("appearance", "dark");

    // When the theme starts
    stop = followTheme();

    // Then the page is dark
    expect(document.documentElement.dataset.theme).toBe("dark");
  });

  it("switches with the system when nothing is stored", () => {
    // Given no stored choice, a system that prefers dark and a started theme
    const system = stubSystem(false);
    stop = followTheme();

    // When the system switches to light
    system.change(true);

    // Then the page turns light
    expect(document.documentElement.dataset.theme).toBe("light");
  });

  it("ignores system changes while a choice is stored", () => {
    // Given a stored dark choice, a system that prefers dark and a started theme
    const system = stubSystem(false);
    localStorage.setItem("appearance", "dark");
    stop = followTheme();

    // When the system switches to light
    system.change(true);

    // Then the page stays dark
    expect(document.documentElement.dataset.theme).toBe("dark");
  });
});
