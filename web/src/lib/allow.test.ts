import { describe, expect, it } from "vitest";
import { ALLOW_TOOLS, LEVELS } from "./allow";

const describedAs = (name: string) => {
  const tool = ALLOW_TOOLS.find((t) => t.name === name);
  return `${tool?.what ?? ""} ${tool?.only ?? ""}`;
};

describe("ALLOW_TOOLS", () => {
  it("Given read_run returns a run's status and its steps When the Allow page describes it Then it says a reader sees what agents wrote and ran", () => {
    // Given
    const name = "read_run";

    // When
    const text = describedAs(name);

    // Then
    expect(text).toMatch(/status/);
    expect(text).toMatch(/sees what agents wrote and ran/);
  });

  it("Given end_work_item refuses while a run is live When the Allow page describes it Then it says so and does not claim to stop runs", () => {
    // Given
    const name = "end_work_item";

    // When
    const text = describedAs(name);

    // Then
    expect(text).toMatch(/queued, running or waiting/);
    expect(text).not.toMatch(/stops? (its |the )?runs/i);
  });
});

describe("LEVELS", () => {
  const factoryWide = [/pause/i, /resume/i, /whole factory/i];

  it.each(LEVELS.map((level) => [level.title, level] as const))(
    "Given the %s level When the Allow page describes it Then it mentions pausing and resuming the whole factory exactly when its tools include pause or resume",
    (_title, level) => {
      // Given
      const canPause = level.tools.includes("pause") || level.tools.includes("resume");

      // When
      const text = level.what;

      // Then
      for (const pattern of factoryWide) {
        if (canPause) expect(text).toMatch(pattern);
        else expect(text).not.toMatch(pattern);
      }
    },
  );
});
