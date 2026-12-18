import { expect, test } from "vitest";
import { parseRoute } from "../router";
import { originHash, originOf, originSegments, type OriginContext } from "./workItemOrigin";

const CONTEXT: OriginContext = { ownFloor: "core", building: "#overview/zoom=150", activity: "#activity/q=csv" };

test("Given a work item opened from Activity When reading its origin Then it leads back to Activity as last left", () => {
  // Given
  const { params } = parseRoute("#work-item/w-13/back=activity");

  // When
  const origin = originOf(params);

  // Then
  expect([origin, originHash(origin, CONTEXT)]).toEqual([{ page: "activity", factory: null }, "#activity/q=csv"]);
});

test("Given a work item opened from Pull requests When reading its origin Then it leads back to #prs", () => {
  // Given
  const { params } = parseRoute("#work-item/w-13/back=prs");

  // When
  const origin = originOf(params);

  // Then
  expect([origin, originHash(origin, CONTEXT)]).toEqual([{ page: "prs", factory: null }, "#prs"]);
});

test("Given a work item opened from the building When reading its origin Then it leads back to the building as last left", () => {
  // Given
  const { params } = parseRoute("#work-item/C-118/back=building");

  // When
  const origin = originOf(params);

  // Then
  expect([origin, originHash(origin, CONTEXT)]).toEqual([{ page: "building", factory: null }, "#overview/zoom=150"]);
});

test("Given a work item opened from a floor's chip When reading its origin Then it leads back to the map of its own floor", () => {
  // Given
  const { params } = parseRoute("#work-item/C-118/back=floor");

  // When
  const origin = originOf(params);

  // Then
  expect([origin, originHash(origin, CONTEXT)]).toEqual([{ page: "floor", factory: null }, "#overview/factory=core"]);
});

test("Given a back=floor work item whose floor is not known yet When reading where it leads back Then it is the building", () => {
  // Given
  const origin = originOf(parseRoute("#work-item/C-118/back=floor").params);

  // When
  const back = originHash(origin, { ...CONTEXT, ownFloor: null });

  // Then
  expect(back).toBe("#overview/zoom=150");
});

test("Given Go's older address back=overview/factory=full When reading its origin Then it is that floor, leading back to its map", () => {
  // Given
  const { params } = parseRoute("#work-item/w-13/back=overview/factory=full");

  // When
  const origin = originOf(params);

  // Then
  expect([origin, originHash(origin, CONTEXT)]).toEqual([{ page: "floor", factory: "full" }, "#overview/factory=full"]);
});

test("Given Go's older address back=overview When reading its origin Then it is the building", () => {
  // Given
  const { params } = parseRoute("#work-item/w-13/back=overview");

  // When
  const origin = originOf(params);

  // Then
  expect(origin).toEqual({ page: "building", factory: null });
});

test("Given a plain work item address When reading its origin Then it has none and leads back to Work items", () => {
  // Given
  const { params } = parseRoute("#work-item/w-13");

  // When
  const origin = originOf(params);

  // Then
  expect([origin, originHash(origin, CONTEXT)]).toEqual([{ page: null, factory: null }, "#work-items"]);
});

test("Given an unknown back= value When reading its origin Then it has none", () => {
  // Given
  const { params } = parseRoute("#work-item/w-13/back=somewhere");

  // When
  const origin = originOf(params);

  // Then
  expect(origin).toEqual({ page: null, factory: null });
});

test("Given the building and a floor's chip When writing their segments Then they are the old client's back=building and back=floor", () => {
  // Given
  const origins = [
    { page: "building", factory: null },
    { page: "floor", factory: null },
  ] as const;

  // When
  const segments = origins.map(originSegments);

  // Then
  expect(segments).toEqual(["/back=building", "/back=floor"]);
});

test("Given an origin When writing its segments into a work item's address Then reading that address gives it back", () => {
  // Given
  const origins = [
    { page: "activity", factory: null },
    { page: "prs", factory: null },
    { page: "building", factory: null },
    { page: "floor", factory: null },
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
  expect([origin, originHash(origin, CONTEXT)]).toEqual([{ page: "issues", factory: null }, "#issues"]);
});

test("Given the old client's address back=inbox When reading its origin Then it is the Issues list", () => {
  // Given
  const { params } = parseRoute("#work-item/w-13/back=inbox");

  // When
  const origin = originOf(params);

  // Then
  expect(origin).toEqual({ page: "issues", factory: null });
});
