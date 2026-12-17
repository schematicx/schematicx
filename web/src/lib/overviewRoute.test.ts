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
