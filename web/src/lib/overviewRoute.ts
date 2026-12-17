export interface OverviewRoute {
  /** The `factory=<key>` segment; null when absent. */
  factory: string | null;
}

const decode = (value: string): string => {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
};

/** Reads `#overview[/factory=<key>]`; null for any other hash. */
export function overviewRouteFromHash(hash: string): OverviewRoute | null {
  const parts = hash.split(/[/?]/);
  if (parts[0] !== "#overview") return null;
  const factory = parts.find((p) => p.startsWith("factory="))?.slice("factory=".length) ?? "";
  return { factory: factory === "" ? null : decode(factory) };
}

/** The hash of the map of a factory. */
export function overviewHash(factory: string): string {
  return `#overview/factory=${encodeURIComponent(factory)}`;
}
