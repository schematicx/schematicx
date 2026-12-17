import { describe, expect, it } from "vitest";
import { METRICS_START, metricsHash, metricsRouteFromHash } from "./usage";

describe("the route", () => {
  it("Given a hash with the old floor= segment When read Then the factory filter stays unset", () => {
    // Given
    const hash = "#metrics/floor=core";

    // When
    const route = metricsRouteFromHash(hash);

    // Then
    expect(route?.factory).toBeNull();
  });

  it("Given a hash with every part When read Then each is taken", () => {
    // Given
    const hash = "#metrics/factory=bugs/station=build/period=2026-11-12..2026-11-16/period-menu";

    // When
    const route = metricsRouteFromHash(hash);

    // Then
    expect(route).toEqual({ factory: "bugs", station: "build", period: "2026-11-12..2026-11-16", menu: "period", scale: "linear", small: "show", line: "ratio", window: 3, month: null, start: null, hover: null });
  });

  it("Given the default route When written Then it is plain #metrics", () => {
    // Given
    const route = { factory: null, station: null, period: "14d", menu: null, scale: "linear", small: "show", line: "ratio", window: 3, month: null, start: null, hover: null } as const;

    // When
    const hash = metricsHash(route);

    // Then
    expect(hash).toBe("#metrics");
  });

  it("Given a filtered route with a menu open When written Then the hash names the factory, station, period and menu", () => {
    // Given
    const route = { factory: "bugs", station: "build", period: "7d", menu: "station", scale: "linear", small: "show", line: "ratio", window: 3, month: null, start: null, hover: null } as const;

    // When
    const hash = metricsHash(route);

    // Then
    expect(hash).toBe("#metrics/factory=bugs/station=build/period=7d/station-menu");
  });

  it("Given a factory and station named with a slash and a space When written Then the names are percent-encoded", () => {
    // Given
    const route = { factory: "a/b", station: "code review", period: "14d", menu: null, scale: "linear", small: "show", line: "ratio", window: 3, month: null, start: null, hover: null } as const;

    // When
    const hash = metricsHash(route);

    // Then
    expect(hash).toBe("#metrics/factory=a%2Fb/station=code%20review");
  });

  it("Given a factory and station named with a slash and a space When written and read back Then the same route returns", () => {
    // Given
    const route = { factory: "a/b", station: "code review", period: "30d", menu: "factory", scale: "log", small: "show", line: "ratio", window: 3, month: null, start: null, hover: null } as const;

    // When
    const read = metricsRouteFromHash(metricsHash(route));

    // Then
    expect(read).toEqual(route);
  });

  it("Given a hash with the factory menu open When read Then the menu is the factory's", () => {
    // Given
    const hash = "#metrics/factory-menu";

    // When
    const route = metricsRouteFromHash(hash);

    // Then
    expect(route).toEqual({ factory: null, station: null, period: "14d", menu: "factory", scale: "linear", small: "show", line: "ratio", window: 3, month: null, start: null, hover: null });
  });

  it("Given a hash with a station and the station menu open When read Then the station is kept and the menu is the station's", () => {
    // Given
    const hash = "#metrics/station=build/station-menu";

    // When
    const route = metricsRouteFromHash(hash);

    // Then
    expect(route).toEqual({ factory: null, station: "build", period: "14d", menu: "station", scale: "linear", small: "show", line: "ratio", window: 3, month: null, start: null, hover: null });
  });

  it("Given a hash with a factory, a period and the period menu When read Then the factory, period and menu are taken", () => {
    // Given
    const hash = "#metrics/factory=core/period=7d/period-menu";

    // When
    const route = metricsRouteFromHash(hash);

    // Then
    expect(route).toEqual({ factory: "core", station: null, period: "7d", menu: "period", scale: "linear", small: "show", line: "ratio", window: 3, month: null, start: null, hover: null });
  });

  it("Given a hash with a station, the log scale and the station menu When read Then the scale is log", () => {
    // Given
    const hash = "#metrics/station=spec/scale=log/station-menu";

    // When
    const route = metricsRouteFromHash(hash);

    // Then
    expect(route).toEqual({ factory: null, station: "spec", period: "14d", menu: "station", scale: "log", small: "show", line: "ratio", window: 3, month: null, start: null, hover: null });
  });

  it("Given a route on the log scale with a period and a menu When written Then scale=log follows the period and precedes the menu", () => {
    // Given
    const route = { factory: null, station: "spec", period: "7d", menu: "factory", scale: "log", small: "show", line: "ratio", window: 3, month: null, start: null, hover: null } as const;

    // When
    const hash = metricsHash(route);

    // Then
    expect(hash).toBe("#metrics/station=spec/period=7d/scale=log/factory-menu");
  });

  it("Given the start route When written Then the hash is plain #metrics with no small segment", () => {
    // Given
    const route = METRICS_START;

    // When
    const hash = metricsHash(route);

    // Then
    expect(hash).toBe("#metrics");
  });

  it("Given a route hiding small PRs on the log scale When written Then small=hide follows scale=log", () => {
    // Given
    const route = { ...METRICS_START, scale: "log", small: "hide" } as const;

    // When
    const hash = metricsHash(route);

    // Then
    expect(hash).toBe("#metrics/scale=log/small=hide");
  });

  it("Given a route hiding small PRs When written and read back Then small is hide", () => {
    // Given
    const route = { ...METRICS_START, station: "build", small: "hide" } as const;

    // When
    const read = metricsRouteFromHash(metricsHash(route));

    // Then
    expect(read).toEqual(route);
  });

  it("Given a hash with small set to anything but hide When read Then small PRs are shown", () => {
    // Given
    const hash = "#metrics/small=yes";

    // When
    const route = metricsRouteFromHash(hash);

    // Then
    expect(route?.small).toBe("show");
  });

  it("Given a hash with hover=12 When read Then hover is 12", () => {
    // Given
    const hash = "#metrics/hover=12";

    // When
    const route = metricsRouteFromHash(hash);

    // Then
    expect(route?.hover).toBe(12);
  });

  it("Given hashes with hover set to a word, a negative number, zero or a fraction When read Then hover is null", () => {
    // Given
    const hashes = ["abc", "-1", "0", "1.5"].map((value) => `#metrics/hover=${value}`);

    // When
    const hovers = hashes.map((hash) => metricsRouteFromHash(hash)?.hover);

    // Then
    expect(hovers).toEqual([null, null, null, null]);
  });

  it("Given a route hovering PR 2002 on the log scale When written and read back Then the same route returns", () => {
    // Given
    const route = { ...METRICS_START, scale: "log", hover: 2002 } as const;

    // When
    const hash = metricsHash(route);

    // Then
    expect([hash, metricsRouteFromHash(hash)]).toEqual(["#metrics/scale=log/hover=2002", route]);
  });

  it("Given a route for each line When written and read back Then the same route returns", () => {
    // Given
    const routes = (["ratio", "weighted-median", "median", "off"] as const).map((line) => ({ ...METRICS_START, line }));

    // When
    const read = routes.map((route) => metricsRouteFromHash(metricsHash(route)));

    // Then
    expect(read).toEqual(routes);
  });

  it("Given a route with the Line menu open When written and read back Then the menu is the line's", () => {
    // Given
    const route = { ...METRICS_START, line: "median", menu: "line" } as const;

    // When
    const read = metricsRouteFromHash(metricsHash(route));

    // Then
    expect(read).toEqual(route);
  });

  it("Given a route for each window with the Window menu open When written and read back Then the same route returns", () => {
    // Given
    const routes = ([1, 3, 7] as const).map((window) => ({ ...METRICS_START, window, menu: "window" as const }));

    // When
    const read = routes.map((route) => metricsRouteFromHash(metricsHash(route)));

    // Then
    expect(read).toEqual(routes);
  });

  it("Given the 3-day window When written Then the hash has no window segment", () => {
    // Given
    const route = { ...METRICS_START, window: 3 } as const;

    // When
    const hash = metricsHash(route);

    // Then
    expect(hash).toBe("#metrics");
  });

  it("Given a median line on a 7-day window with the Window menu When written Then window= follows line= and precedes the menu", () => {
    // Given
    const route = { ...METRICS_START, line: "median", window: 7, menu: "window" } as const;

    // When
    const hash = metricsHash(route);

    // Then
    expect(hash).toBe("#metrics/line=median/window=7/window-menu");
  });

  it("Given a hash with a window of 5 days When read Then the window is 3 days", () => {
    // Given
    const hash = "#metrics/window=5";

    // When
    const route = metricsRouteFromHash(hash);

    // Then
    expect(route?.window).toBe(3);
  });

  it("Given the ratio line When written Then the hash has no line segment", () => {
    // Given
    const route = { ...METRICS_START, line: "ratio" } as const;

    // When
    const hash = metricsHash(route);

    // Then
    expect(hash).toBe("#metrics");
  });

  it("Given a route hiding small PRs on the median line with the Line menu When written Then line= follows small=hide and precedes the menu", () => {
    // Given
    const route = { ...METRICS_START, small: "hide", line: "median", menu: "line" } as const;

    // When
    const hash = metricsHash(route);

    // Then
    expect(hash).toBe("#metrics/small=hide/line=median/line-menu");
  });

  it("Given a hash with an unknown line When read Then the line is the ratio", () => {
    // Given
    const hash = "#metrics/line=bogus";

    // When
    const route = metricsRouteFromHash(hash);

    // Then
    expect(route?.line).toBe("ratio");
  });

  it("Given a hash with the period menu and a month When read Then the month is taken", () => {
    // Given
    const hash = "#metrics/period-menu/month=2026-10";

    // When
    const route = metricsRouteFromHash(hash);

    // Then
    expect(route).toEqual({ factory: null, station: null, period: "14d", menu: "period", scale: "linear", small: "show", line: "ratio", window: 3, month: "2026-10", start: null, hover: null });
  });

  it("Given a hash with a month that is no month When read Then the month is unset", () => {
    // Given
    const hash = "#metrics/period-menu/month=2026-13";

    // When
    const route = metricsRouteFromHash(hash);

    // Then
    expect(route?.month).toBeNull();
  });

  it("Given a route with the period menu and a month When written Then month= follows the menu", () => {
    // Given
    const route = { factory: null, station: null, period: "14d", menu: "period", scale: "linear", small: "show", line: "ratio", window: 3, month: "2026-10", start: null, hover: null } as const;

    // When
    const hash = metricsHash(route);

    // Then
    expect(hash).toBe("#metrics/period-menu/month=2026-10");
  });

  it("Given a hash with the period menu and a start day When read Then the start is taken", () => {
    // Given
    const hash = "#metrics/period-menu/start=2026-11-03";

    // When
    const route = metricsRouteFromHash(hash);

    // Then
    expect(route).toEqual({ factory: null, station: null, period: "14d", menu: "period", scale: "linear", small: "show", line: "ratio", window: 3, month: null, start: "2026-11-03", hover: null });
  });

  it.each(["2026-11-31", "2026-1-3", "soon"])("Given a hash whose start=%s is no day When read Then the start is unset", (start) => {
    // Given
    const hash = `#metrics/period-menu/start=${start}`;

    // When
    const route = metricsRouteFromHash(hash);

    // Then
    expect(route?.start).toBeNull();
  });

  it("Given a route with the period menu, a month and a start When written Then start= follows the month", () => {
    // Given
    const route = { factory: null, station: null, period: "14d", menu: "period", scale: "linear", small: "show", line: "ratio", window: 3, month: "2026-10", start: "2026-10-20", hover: null } as const;

    // When
    const hash = metricsHash(route);

    // Then
    expect(hash).toBe("#metrics/period-menu/month=2026-10/start=2026-10-20");
  });

  it("Given the old #usage hash When read Then it is not a Metrics route", () => {
    // Given
    const hash = "#usage";

    // When
    const route = metricsRouteFromHash(hash);

    // Then
    expect(route).toBeNull();
  });

  it("Given a hash of another page When read Then it is not a Metrics route", () => {
    // Given
    const hash = "#activity/period=7d";

    // When
    const route = metricsRouteFromHash(hash);

    // Then
    expect(route).toBeNull();
  });
});
