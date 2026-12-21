export type Appearance = "light" | "dark" | "system";
export type Theme = "light" | "dark";

export const APPEARANCE_KEY = "factoryAppearance";
const APPEARANCES: readonly Appearance[] = ["light", "dark", "system"];

const isAppearance = (raw: string | null): raw is Appearance => APPEARANCES.some((appearance) => appearance === raw);

export function parseAppearance(raw: string | null): Appearance {
  return isAppearance(raw) ? raw : "dark";
}

export function resolveTheme(appearance: Appearance, systemPrefersLight: boolean): Theme {
  if (appearance === "system") return systemPrefersLight ? "light" : "dark";
  return appearance;
}

type Store = Pick<Storage, "getItem" | "setItem">;

// Holds the chosen appearance and writes the resolved theme to `data-theme`; in System it follows the OS live.
export class ThemeController {
  private current: Appearance;
  private readonly listeners = new Set<() => void>();
  private readonly onSystemChange = () => this.apply();

  constructor(
    private readonly storage: Store,
    private readonly media: MediaQueryList,
    private readonly root: HTMLElement,
  ) {
    this.current = parseAppearance(this.read());
  }

  get appearance(): Appearance {
    return this.current;
  }

  start(): void {
    this.media.addEventListener("change", this.onSystemChange);
    this.apply();
  }

  stop(): void {
    this.media.removeEventListener("change", this.onSystemChange);
  }

  set(appearance: Appearance): void {
    this.current = appearance;
    this.write(appearance);
    this.apply();
    this.listeners.forEach((listener) => listener());
  }

  subscribe(listener: () => void): () => void {
    this.listeners.add(listener);
    return () => void this.listeners.delete(listener);
  }

  private apply(): void {
    this.root.dataset['theme'] = resolveTheme(this.current, this.media.matches);
  }

  // Storage can be blocked (private windows); the choice then lasts for this page only.
  private read(): string | null {
    try {
      return this.storage.getItem(APPEARANCE_KEY);
    } catch {
      return null;
    }
  }

  private write(appearance: Appearance): void {
    try {
      this.storage.setItem(APPEARANCE_KEY, appearance);
    } catch {
      /* see read */
    }
  }
}

let shared: ThemeController | null = null;

// The page's one controller, over localStorage, the light-scheme media query and <html>.
export function pageTheme(): ThemeController {
  shared ??= new ThemeController(
    window.localStorage,
    window.matchMedia("(prefers-color-scheme: light)"),
    document.documentElement,
  );
  return shared;
}
