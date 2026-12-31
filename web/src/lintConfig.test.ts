import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

const record = (value: unknown): Record<string, unknown> =>
  typeof value === "object" && value !== null ? Object.fromEntries(Object.entries(value)) : {};
const list = (value: unknown): unknown[] => (Array.isArray(value) ? value : []);
const readJSON = (path: string) => record(JSON.parse(readFileSync(path, "utf8")));

describe("oxlint's strict type rules", () => {
  it("Given the files the type check includes When the oxlint overrides are read Then the strict rules name each", () => {
    // Given the files tsconfig.json includes besides src
    const configs = list(readJSON("tsconfig.json")["include"]).filter((path) => path !== "src");

    // When reading the override that turns on the strict type rules
    const strict = list(readJSON(".oxlintrc.json")["overrides"])
      .map(record)
      .find((o) => "typescript/no-unsafe-assignment" in record(o["rules"]));

    // Then it names src and each of those files
    expect(list(strict?.["files"])).toEqual(expect.arrayContaining(["src/**/*.ts", "src/**/*.tsx", ...configs]));
  });
});
