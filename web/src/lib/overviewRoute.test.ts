import { describe, expect, it } from "vitest";
import { overviewHash, overviewRouteFromHash } from "./overviewRoute";

describe("overviewRouteFromHash", () => {
  it("Given a hash without a factory segment When parsed Then the factory is null", () => {
    // Given / When
    const route = overviewRouteFromHash("#overview");

    // Then
    expect(route?.factory).toBeNull();
  });

  it("Given a hash with an empty factory value When parsed Then the factory is null", () => {
    // Given / When
    const route = overviewRouteFromHash("#overview/factory=");

    // Then
    expect(route?.factory).toBeNull();
  });

  it("Given a percent-encoded factory key When parsed Then the key is decoded", () => {
    // Given / When
    const route = overviewRouteFromHash("#overview/factory=a%2Fb");

    // Then
    expect(route?.factory).toBe("a/b");
  });

  it("Given a factory key with a malformed escape When parsed Then the key is returned as written", () => {
    // Given / When
    const route = overviewRouteFromHash("#overview/factory=%E0%A4%A");

    // Then
    expect(route?.factory).toBe("%E0%A4%A");
  });

  it("Given a hash that does not start with overview When parsed Then the route is null", () => {
    // Given / When
    const route = overviewRouteFromHash("#settings/factory=core");

    // Then
    expect(route).toBeNull();
  });
});

describe("overviewHash", () => {
  it("Given a factory key When the hash is built Then it is the factory hash", () => {
    // Given / When
    const hash = overviewHash("core");

    // Then
    expect(hash).toBe("#overview/factory=core");
  });

  it("Given a key with a slash When the hash is built and parsed Then it reads back the same key", () => {
    // Given / When
    const route = overviewRouteFromHash(overviewHash("a/b"));

    // Then
    expect(route?.factory).toBe("a/b");
  });
});

describe("overviewRouteFromHash zoom", () => {
  it("Given a hash without a zoom segment When parsed Then the zoom is null", () => {
    // Given / When
    const route = overviewRouteFromHash("#overview/factory=full");

    // Then
    expect(route?.zoom).toBeNull();
  });

  it("Given factory=full and zoom=80 When parsed Then the factory is full and the zoom is 80", () => {
    // Given / When
    const route = overviewRouteFromHash("#overview/factory=full/zoom=80");

    // Then
    expect(route).toEqual({ factory: "full", zoom: 80, station: null });
  });

  it.each([
    ["500", 200],
    ["30", 50],
  ])("Given zoom=%s outside 50 to 200 When parsed Then the zoom is clamped to %i", (value, clamped) => {
    // Given / When
    const route = overviewRouteFromHash(`#overview/factory=full/zoom=${value}`);

    // Then
    expect(route?.zoom).toBe(clamped);
  });

  it.each(["abc", "", "1.5", "-20", "12px"])("Given zoom=%s, not an integer When parsed Then the zoom is null", (value) => {
    // Given / When
    const route = overviewRouteFromHash(`#overview/zoom=${value}`);

    // Then
    expect(route?.zoom).toBeNull();
  });
});

describe("overviewHash zoom", () => {
  it("Given a factory and a zoom of 130 When the hash is built and parsed Then it reads back the factory and 130", () => {
    // Given
    const hash = overviewHash("core", 130);

    // When
    const route = overviewRouteFromHash(hash);

    // Then
    expect(hash).toBe("#overview/factory=core/zoom=130");
    expect(route).toEqual({ factory: "core", zoom: 130, station: null });
  });

  it("Given no factory and a zoom of 80 When the hash is built Then it is #overview/zoom=80", () => {
    // Given / When
    const hash = overviewHash(null, 80);

    // Then
    expect(hash).toBe("#overview/zoom=80");
  });
});

describe("overviewRouteFromHash station", () => {
  it("Given a hash without a station segment When parsed Then the station is null", () => {
    // Given / When
    const route = overviewRouteFromHash("#overview/factory=full");

    // Then
    expect(route?.station).toBeNull();
  });

  it("Given factory=full and station=triage When parsed Then the station is triage", () => {
    // Given / When
    const route = overviewRouteFromHash("#overview/factory=full/station=triage");

    // Then
    expect(route).toEqual({ factory: "full", zoom: null, station: "triage" });
  });

  it("Given an empty station value When parsed Then the station is null", () => {
    // Given / When
    const route = overviewRouteFromHash("#overview/station=");

    // Then
    expect(route?.station).toBeNull();
  });
});

describe("overviewHash station", () => {
  it("Given a factory, a zoom and a station When the hash is built and parsed Then it reads back all three", () => {
    // Given
    const hash = overviewHash("full", 80, "triage");

    // When
    const route = overviewRouteFromHash(hash);

    // Then
    expect(hash).toBe("#overview/factory=full/zoom=80/station=triage");
    expect(route).toEqual({ factory: "full", zoom: 80, station: "triage" });
  });

  it("Given a station with a slash When the hash is built and parsed Then it reads back the same station", () => {
    // Given / When
    const route = overviewRouteFromHash(overviewHash(null, null, "a/b"));

    // Then
    expect(route?.station).toBe("a/b");
  });
});
