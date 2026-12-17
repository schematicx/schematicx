import { expect, test } from "vitest";
import { providerLine } from "./provider";

test("Given a codex run with a model When its provider line is made Then it reads Codex and the model", () => {
  // Given
  const run = { provider: "codex", model: "gpt-5" } as const;

  // When
  const line = providerLine(run);

  // Then
  expect(line).toBe("Codex · gpt-5");
});

test("Given a codex run without a model When its provider line is made Then it reads Codex alone", () => {
  // Given
  const run = { provider: "codex" } as const;

  // When
  const line = providerLine(run);

  // Then
  expect(line).toBe("Codex");
});

test("Given a claude run When its provider line is made Then there is none", () => {
  // Given
  const run = { provider: "claude", model: "opus" } as const;

  // When
  const line = providerLine(run);

  // Then
  expect(line).toBeUndefined();
});
