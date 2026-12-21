import { readFileSync } from "node:fs";
import { afterEach, describe, expect, it, vi } from "vitest";
import { APPEARANCE_KEY, parseAppearance, resolveTheme } from "./theme";

const script = readFileSync("public/theme-init.js", "utf8");
// oxlint-disable-next-line typescript/no-implied-eval, typescript/no-unsafe-type-assertion -- runs public/theme-init.js as the page's inline script would; a Function has no call type
const runScript = new Function(script) as () => void;

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
  document.documentElement.removeAttribute("data-theme");
});

function runInit(stored: string | null, systemLight: boolean): string | undefined {
  localStorage.clear();
  if (stored !== null) localStorage.setItem(APPEARANCE_KEY, stored);
  vi.stubGlobal("matchMedia", () => ({ matches: systemLight }));
  runScript();
  return document.documentElement.dataset['theme'];
}

describe("theme-init.js", () => {
  const stored = [null, "light", "dark", "system", "garbage"];
  const cases = stored.flatMap((value) => [false, true].map((systemLight) => [value, systemLight] as const));

  it.each(cases)(
    "Given %j stored and system light=%s When it runs Then it picks what the theme module resolves",
    (value, systemLight) => {
      // Given
      const expected = resolveTheme(parseAppearance(value), systemLight);

      // When
      const applied = runInit(value, systemLight);

      // Then
      expect(applied).toBe(expected);
    },
  );

  it("Given blocked storage When it runs Then the page is dark", () => {
    // Given
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    vi.stubGlobal("matchMedia", () => ({ matches: true }));

    // When
    runScript();

    // Then
    expect(document.documentElement.dataset['theme']).toBe("dark");
  });
});

describe("the pages that load the app", () => {
  it.each([["index.html"], ["fixtures.html"]])(
    "Given %s When its scripts are read in order Then theme-init.js comes before the app's module",
    (page) => {
      // Given
      const html = readFileSync(page, "utf8");

      // When
      const scripts = [...html.matchAll(/<script\b[^>]*\bsrc="([^"]+)"/g)].map((match) => match[1]);

      // Then
      expect(scripts.indexOf("/theme-init.js")).toBeGreaterThanOrEqual(0);
      expect(scripts.indexOf("/theme-init.js")).toBeLessThan(scripts.findIndex((src) => src?.startsWith("/src/")));
    },
  );
});
