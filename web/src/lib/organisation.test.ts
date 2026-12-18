import { expect, test } from "vitest";
import { organisationOf } from "./organisation";

test("Given repositories of one owner When naming the organisation Then it is that owner", () => {
  // Given
  const repositories = ["acme/layout-studio", "acme/billing"];

  // When
  const organisation = organisationOf(repositories);

  // Then
  expect(organisation).toBe("acme");
});

test("Given repositories of two owners When naming the organisation Then there is none", () => {
  // Given
  const repositories = ["acme/layout-studio", "globex/billing"];

  // When
  const organisation = organisationOf(repositories);

  // Then
  expect(organisation).toBeUndefined();
});

test("Given no repositories When naming the organisation Then there is none", () => {
  // Given
  const repositories: string[] = [];

  // When
  const organisation = organisationOf(repositories);

  // Then
  expect(organisation).toBeUndefined();
});
