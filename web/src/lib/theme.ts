// The stored dark/light choice wins; without one the page follows the system. public/theme-init.js mirrors this.

export type Theme = "dark" | "light";

export const APPEARANCE_KEY = "appearance";
const PREFERS_LIGHT = "(prefers-color-scheme: light)";

function storedTheme(): Theme | undefined {
  try {
    const value = localStorage.getItem(APPEARANCE_KEY);
    return value === "dark" || value === "light" ? value : undefined;
  } catch {
    return undefined;
  }
}

function systemTheme(): Theme {
  return window.matchMedia?.(PREFERS_LIGHT).matches ? "light" : "dark";
}

export function currentTheme(): Theme {
  return storedTheme() ?? systemTheme();
}

export function applyTheme(): Theme {
  const theme = currentTheme();
  document.documentElement.dataset.theme = theme;
  return theme;
}

/** Applies the theme and keeps following the system while nothing is stored. Returns a function that stops following. */
export function followTheme(): () => void {
  applyTheme();
  const query = window.matchMedia?.(PREFERS_LIGHT);
  if (!query?.addEventListener) return () => {};
  const onChange = () => {
    if (storedTheme() === undefined) applyTheme();
  };
  query.addEventListener("change", onChange);
  return () => query.removeEventListener("change", onChange);
}
