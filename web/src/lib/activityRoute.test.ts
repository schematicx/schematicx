import { expect, test } from "vitest";
import { ACTIVITY_START, activityHash, activityRouteFromHash } from "./activityRoute";

test("Given the plain #activity hash When reading it Then it is the start route: no search, every factory and kind, 14d, no menu", () => {
  // Given
  const hash = "#activity";

  // When
  const route = activityRouteFromHash(hash);

  // Then
  expect(route).toEqual({ q: "", factories: [], events: [], period: "14d", menu: null });
});

test("Given the start route When writing its hash Then it is #activity", () => {
  // Given
  const route = ACTIVITY_START;

  // When
  const hash = activityHash(route);

  // Then
  expect(hash).toBe("#activity");
});

test("Given a hash of another page When reading it as the Activity route Then there is none", () => {
  // Given
  const hash = "#prs/factory=full";

  // When
  const route = activityRouteFromHash(hash);

  // Then
  expect(route).toBeNull();
});

test.each([
  "#activity/q=csv%20export%20%2F%20%2312",
  "#activity/factory=full,minimal",
  "#activity/event=merged,fail",
  "#activity/period=24h",
  "#activity/period=7d",
  "#activity/period=30d",
  "#activity/period=90d",
  "#activity/period=max",
  "#activity/factory-menu",
  "#activity/event-menu",
  "#activity/period-menu",
  "#activity/q=snap/factory=minimal,full/event=fail,need/period=7d/event-menu",
])("Given the hash %s When reading it and writing it again Then the same hash comes back", (hash) => {
  // Given the hash

  // When
  const again = activityHash(activityRouteFromHash(hash)!);

  // Then
  expect(again).toBe(hash);
});

test("Given an unknown period When reading the hash Then the period is 14d", () => {
  // Given
  const hash = "#activity/period=bogus";

  // When
  const route = activityRouteFromHash(hash);

  // Then
  expect(route?.period).toBe("14d");
});

test("Given an unknown event kind among known ones When reading the hash Then only the known kinds are kept", () => {
  // Given
  const hash = "#activity/event=merged,bogus,fail";

  // When
  const route = activityRouteFromHash(hash);

  // Then
  expect(route?.events).toEqual(["merged", "fail"]);
});
