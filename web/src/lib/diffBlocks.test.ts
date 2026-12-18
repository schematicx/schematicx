import { describe, expect, it } from "vitest";
import { diffBlocks } from "./diffBlocks";

describe("diffBlocks", () => {
  it.each([
    [10, 0, { green: 5, red: 0, empty: 0 }],
    [0, 10, { green: 0, red: 5, empty: 0 }],
    [5, 5, { green: 3, red: 2, empty: 0 }],
    [1000, 1, { green: 4, red: 1, empty: 0 }],
    [0, 0, { green: 0, red: 0, empty: 5 }],
  ])("Given %i added and %i removed lines When blocks are computed Then they split as %j", (added, removed, expected) => {
    // Given
    const counts = { added, removed };

    // When
    const blocks = diffBlocks(counts.added, counts.removed);

    // Then
    expect(blocks).toEqual(expected);
  });
});
