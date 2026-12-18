import assert from "node:assert/strict";
import { describe, test } from "node:test";
import { intersectBox, unionBox } from "./lib.mjs";

describe("exempt box", () => {
  test("Given a short box on one page and a wider one on the other When joining them Then the union covers both", () => {
    // Given
    const boxes = [{ x: 60, y: 850, width: 40, height: 16 }, { x: 58, y: 852, width: 60, height: 12 }];

    // When
    const box = unionBox(boxes);

    // Then
    assert.deepEqual(box, { x: 58, y: 850, width: 60, height: 16 });
  });

  test("Given a target absent from both pages When joining its boxes Then there is no box", () => {
    // Given
    const boxes = [null, null];

    // When
    const box = unionBox(boxes);

    // Then
    assert.equal(box, null);
  });
});

describe("shared box", () => {
  test("Given a page area below a bar on one page and from the top on the other When intersecting them Then only the area below the bar is left", () => {
    // Given
    const boxes = [{ x: 260, y: 48, width: 1180, height: 852 }, { x: 260, y: 0, width: 1180, height: 900 }];

    // When
    const box = intersectBox(boxes);

    // Then
    assert.deepEqual(box, { x: 260, y: 48, width: 1180, height: 852 });
  });

  test("Given a box absent from one page When intersecting Then there is no box", () => {
    // Given
    const boxes = [{ x: 260, y: 48, width: 1180, height: 852 }, null];

    // When
    const box = intersectBox(boxes);

    // Then
    assert.equal(box, null);
  });
});
