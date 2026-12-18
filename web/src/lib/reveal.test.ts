import { describe, expect, it } from "vitest";
import { BASE_UNITS_PER_SECOND, stepReveal } from "./reveal";

const run = (state: { rev: number; rate: number }, seconds: number, recv: number, finished: boolean, dt = 1 / 60) => {
  let s = state;
  for (let t = 0; t < seconds; t += dt) s = stepReveal(s, dt, recv, finished);
  return s;
};

describe("stepReveal", () => {
  it("Given a steady feed of 30 units a second When 5 seconds pass Then the reveal keeps up with a short lag and no sprint", () => {
    // Given
    let s = { rev: 0, rate: BASE_UNITS_PER_SECOND };

    // When
    for (let frame = 1; frame <= 300; frame++) s = stepReveal(s, 1 / 60, (frame / 60) * 30, false);

    // Then
    expect(s.rev).toBeGreaterThan(140);
    expect(s.rev).toBeLessThanOrEqual(150);
    expect(s.rate).toBeLessThan(40);
  });

  it("Given a burst of received units When frames pass Then the rate rises gradually instead of jumping", () => {
    // Given
    const start = { rev: 0, rate: BASE_UNITS_PER_SECOND };

    // When
    const firstFrame = stepReveal(start, 1 / 60, 200, false);
    const later = run(start, 1, 200, false);

    // Then
    expect(firstFrame.rate - BASE_UNITS_PER_SECOND).toBeLessThan(10);
    expect(later.rate).toBeGreaterThan(firstFrame.rate);
  });

  it("Given a large backlog and a finished message When stepping Then the rate never exceeds ten percent over the base", () => {
    // Given
    const start = { rev: 0, rate: BASE_UNITS_PER_SECOND };

    // When
    const s = run(start, 3, 500, true);

    // Then
    expect(s.rate).toBeLessThanOrEqual(BASE_UNITS_PER_SECOND * 1.1 + 1e-9);
  });

  it("Given everything is revealed When stepping Then the position stops at what was received", () => {
    // Given
    const start = { rev: 9, rate: 40 };

    // When
    const s = run(start, 2, 10, false);

    // Then
    expect(s.rev).toBe(10);
  });

  it("Given a long frame When stepping Then the position still never passes what was received", () => {
    // Given
    const start = { rev: 0, rate: 400 };

    // When
    const s = stepReveal(start, 5, 3, false);

    // Then
    expect(s.rev).toBe(3);
  });
});
