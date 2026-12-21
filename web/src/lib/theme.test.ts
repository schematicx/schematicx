import { describe, expect, it, vi } from "vitest";
import { APPEARANCE_KEY, ThemeController, parseAppearance, resolveTheme } from "./theme";

class FakeMedia extends EventTarget {
  matches: boolean;
  constructor(matches: boolean) {
    super();
    this.matches = matches;
  }
  flip(matches: boolean) {
    this.matches = matches;
    this.dispatchEvent(new Event("change"));
  }
}

function memoryStorage(initial: Record<string, string> = {}) {
  const data = new Map(Object.entries(initial));
  return { getItem: (k: string) => data.get(k) ?? null, setItem: (k: string, v: string) => void data.set(k, v) };
}

const setup = (stored: Record<string, string> = {}, systemLight = false) => {
  const media = new FakeMedia(systemLight);
  const storage = memoryStorage(stored);
  const root = document.createElement("html");
  const controller = new ThemeController(storage, media as unknown as MediaQueryList, root);
  return { media, storage, root, controller };
};

describe("parseAppearance", () => {
  it.each([["light"], ["dark"], ["system"]])("Given %s stored When parsing Then keep it", (raw) => {
    // Given / When
    const parsed = parseAppearance(raw);

    // Then
    expect(parsed).toBe(raw);
  });

  it.each([[null], [""], ["sepia"], ["1"]])("Given %j stored When parsing Then default to dark", (raw) => {
    // Given / When
    const parsed = parseAppearance(raw);

    // Then
    expect(parsed).toBe("dark");
  });
});

describe("resolveTheme", () => {
  it.each([
    ["light", false, "light"],
    ["light", true, "light"],
    ["dark", true, "dark"],
    ["dark", false, "dark"],
    ["system", true, "light"],
    ["system", false, "dark"],
  ] as const)("Given %s with system light=%s When resolving Then %s", (appearance, systemLight, expected) => {
    // Given / When
    const theme = resolveTheme(appearance, systemLight);

    // Then
    expect(theme).toBe(expected);
  });
});

describe("ThemeController", () => {
  it("Given nothing stored When started Then the dark theme applies", () => {
    // Given
    const { controller, root } = setup();

    // When
    controller.start();

    // Then
    expect(root.dataset['theme']).toBe("dark");
    expect(controller.appearance).toBe("dark");
  });

  it("Given light stored When started Then the light theme applies", () => {
    // Given
    const { controller, root } = setup({ [APPEARANCE_KEY]: "light" });

    // When
    controller.start();

    // Then
    expect(root.dataset['theme']).toBe("light");
  });

  it("Given Light is chosen When set Then it applies at once and is persisted", () => {
    // Given
    const { controller, root, storage } = setup();
    controller.start();

    // When
    controller.set("light");

    // Then
    expect(root.dataset['theme']).toBe("light");
    expect(storage.getItem(APPEARANCE_KEY)).toBe("light");
  });

  it("Given a saved choice When a new controller starts Then it restores it", () => {
    // Given
    const first = setup();
    first.controller.set("light");
    const root = document.createElement("html");

    // When
    new ThemeController(first.storage, new FakeMedia(false) as unknown as MediaQueryList, root).start();

    // Then
    expect(root.dataset['theme']).toBe("light");
  });

  it("Given System and a light OS When the OS turns dark Then the theme follows live", () => {
    // Given
    const { controller, root, media } = setup({ [APPEARANCE_KEY]: "system" }, true);
    controller.start();

    // When
    media.flip(false);

    // Then
    expect(root.dataset['theme']).toBe("dark");
  });

  it("Given Dark chosen When the OS turns light Then the theme stays dark", () => {
    // Given
    const { controller, root, media } = setup({ [APPEARANCE_KEY]: "dark" });
    controller.start();

    // When
    media.flip(true);

    // Then
    expect(root.dataset['theme']).toBe("dark");
  });

  it("Given a stopped controller When the OS changes Then nothing changes", () => {
    // Given
    const { controller, root, media } = setup({ [APPEARANCE_KEY]: "system" }, true);
    controller.start();
    controller.stop();

    // When
    media.flip(false);

    // Then
    expect(root.dataset['theme']).toBe("light");
  });

  it("Given a listener When the appearance is set Then it is told once", () => {
    // Given
    const { controller } = setup();
    const listener = vi.fn();
    controller.subscribe(listener);

    // When
    controller.set("system");

    // Then
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it("Given storage that refuses writes When set Then the theme still applies", () => {
    // Given
    const root = document.createElement("html");
    const storage = {
      getItem: () => null,
      setItem: () => {
        throw new Error("quota");
      },
    };
    const controller = new ThemeController(storage, new FakeMedia(false) as unknown as MediaQueryList, root);

    // When
    controller.set("light");

    // Then
    expect(root.dataset['theme']).toBe("light");
  });

  it("Given storage that refuses reads When started Then the theme is dark", () => {
    // Given
    const root = document.createElement("html");
    const storage = {
      getItem: () => {
        throw new Error("blocked");
      },
      setItem: () => undefined,
    };
    const controller = new ThemeController(storage, new FakeMedia(true) as unknown as MediaQueryList, root);

    // When
    controller.start();

    // Then
    expect(root.dataset['theme']).toBe("dark");
  });
});
