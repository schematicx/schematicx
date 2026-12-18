import { expect, test } from "vitest";
import { PULL_REQUESTS_START, pullRequestsHash, pullRequestsRouteFromHash, type PullRequestsRoute } from "./pullRequestsRoute";

test("Given the plain #prs hash When reading it Then it is Open in every factory, Newest, with no search and no menu", () => {
  // Given
  const hash = "#prs";

  // When
  const route = pullRequestsRouteFromHash(hash);

  // Then
  expect(route).toEqual(PULL_REQUESTS_START);
});

test("Given the start route When writing its hash Then every default is left out", () => {
  // Given
  const route = PULL_REQUESTS_START;

  // When
  const hash = pullRequestsHash(route);

  // Then
  expect(hash).toBe("#prs");
});

test("Given a hash of another page When reading it as the Pull requests route Then there is none", () => {
  // Given
  const hash = "#metrics/factory=full";

  // When
  const route = pullRequestsRouteFromHash(hash);

  // Then
  expect(route).toBeNull();
});

test("Given a route with every filter set and every menu open When writing and reading its hash Then the same route comes back", () => {
  // Given
  const route: PullRequestsRoute = { status: "merged", factory: "full", sort: "oldest", q: "csv export / #12", statusMenu: true, factoryMenu: true, sortMenu: true };

  // When
  const hash = pullRequestsHash(route);

  // Then
  expect(hash).toBe("#prs/state=merged/factory=full/q=csv%20export%20%2F%20%2312/sort=oldest/status-menu/factory-menu/sort-menu");
  expect(pullRequestsRouteFromHash(hash)).toEqual(route);
});

test.each([
  ["an unknown state", "#prs/state=bogus"],
  ["an unknown sort", "#prs/sort=biggest"],
  ["an empty factory", "#prs/factory="],
])("Given %s When reading the hash Then it reads as the start route", (_, hash) => {
  // Given the hash

  // When
  const route = pullRequestsRouteFromHash(hash);

  // Then
  expect(route).toEqual(PULL_REQUESTS_START);
});

test("Given an unknown factory key When reading the hash Then the key is kept for the page to read as every factory", () => {
  // Given
  const hash = "#prs/factory=nope";

  // When
  const route = pullRequestsRouteFromHash(hash);

  // Then
  expect(route?.factory).toBe("nope");
});
