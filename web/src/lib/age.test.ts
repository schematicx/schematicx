import { describe, expect, it } from "vitest";
import { ago } from "./age";

const NOW = Date.UTC(2026, 10, 4, 12, 0, 0);
const minutes = (n: number) => n * 60_000;

describe("ago", () => {
  it.each([
    [0, "now"],
    [minutes(0.99), "now"],
    [minutes(1), "1m"],
    [minutes(5), "5m"],
    [minutes(59), "59m"],
    [minutes(60), "1h"],
    [minutes(2 * 60), "2h"],
    [minutes(23 * 60 + 59), "23h"],
    [minutes(24 * 60), "1d"],
    [minutes(3 * 24 * 60 + 5), "3d"],
  ])("Given a wait %i ms old When its age is shown Then it reads %s", (age, text) => {
    // Given
    const at = NOW - age;

    // When
    const label = ago(at, NOW);

    // Then
    expect(label).toBe(text);
  });

  it("Given a time slightly ahead of this clock When its age is shown Then it reads now", () => {
    // Given
    const at = NOW + 5_000;

    // When
    const label = ago(at, NOW);

    // Then
    expect(label).toBe("now");
  });
});
