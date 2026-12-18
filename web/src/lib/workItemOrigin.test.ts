import { expect, test } from "vitest";
import { parseRoute } from "../router";
import { originHash, originOf, originSegments } from "./workItemOrigin";

test("Given a work item opened from Activity When reading its origin Then it leads back to #activity", () => {
  // Given
  const { params } = parseRoute("#work-item/w-13/back=activity");

  // When
  const origin = originOf(params);

  // Then
  expect([origin, originHash(origin)]).toEqual([{ page: "activity", factory: null }, "#activity"]);
});

test("Given a work item opened from Pull requests When reading its origin Then it leads back to #prs", () => {
  // Given
  const { params } = parseRoute("#work-item/w-13/back=prs");

  // When
  const origin = originOf(params);

  // Then
  expect([origin, originHash(origin)]).toEqual([{ page: "prs", factory: null }, "#prs"]);
});

test("Given a work item opened from a factory's map When reading its origin Then it is that floor, leading back to its map", () => {
  // Given
  const { params } = parseRoute("#work-item/w-13/back=overview/factory=full");

  // When
  const origin = originOf(params);

  // Then
  expect([origin, originHash(origin)]).toEqual([{ page: "floor", factory: "full" }, "#overview/factory=full"]);
});

test("Given a plain work item address When reading its origin Then it has none and leads back to Work items", () => {
  // Given
  const { params } = parseRoute("#work-item/w-13");

  // When
  const origin = originOf(params);

  // Then
  expect([origin, originHash(origin)]).toEqual([{ page: null, factory: null }, "#work-items"]);
});

test("Given an origin When writing its segments into a work item's address Then reading that address gives it back", () => {
  // Given
  const origins = [
    { page: "activity", factory: null },
    { page: "prs", factory: null },
    { page: "floor", factory: "full" },
    { page: null, factory: null },
  ] as const;

  // When
  const read = origins.map((origin) => originOf(parseRoute(`#work-item/w-13${originSegments(origin)}`).params));

  // Then
  expect(read).toEqual(origins);
});

test("Given a work item opened from the Issues list When reading its origin Then it leads back to #issues", () => {
  // Given
  const { params } = parseRoute("#work-item/w-13/back=issues");

  // When
  const origin = originOf(params);

  // Then
  expect([origin, originHash(origin)]).toEqual([{ page: "issues", factory: null }, "#issues"]);
});

test("Given the old client's address back=inbox When reading its origin Then it is the Issues list", () => {
  // Given
  const { params } = parseRoute("#work-item/w-13/back=inbox");

  // When
  const origin = originOf(params);

  // Then
  expect(origin).toEqual({ page: "issues", factory: null });
});
