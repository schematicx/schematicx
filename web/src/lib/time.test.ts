import { expect, test } from "vitest";
import { agoText } from "./time";

test.each([
  [30, "just now"],
  [5 * 60 + 59, "5m ago"],
  [3 * 3600 + 120, "3h ago"],
  [2 * 86400 + 3600, "2d ago"],
])("Given %i seconds When shown as an age Then it reads %s", (seconds, text) => {
  // Given
  const age = seconds;

  // When
  const shown = agoText(age);

  // Then
  expect(shown).toBe(text);
});
