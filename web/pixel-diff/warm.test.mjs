import assert from "node:assert/strict";
import { describe, test } from "node:test";
import { readFingerprint, warmFailureMessage } from "./lib.mjs";

describe("the warm-up failure message", () => {
  test("Given two page errors When the failure message is written Then it holds the heading and both error messages", () => {
    // Given
    const errors = ["Error: warm-up probe", "Cannot read properties of null (reading 'useState')"];

    // When
    const message = warmFailureMessage(errors, 30);

    // Then
    assert.ok(message.startsWith("Pixel-diff warm-up: the fixtures page did not render:"), message);
    assert.ok(message.includes("Error: warm-up probe"), message);
    assert.ok(message.includes("Cannot read properties of null (reading 'useState')"), message);
  });

  test("Given no page errors When the failure message is written for a 30 s limit Then it says #root did not render within 30 s", () => {
    // Given
    const errors = [];

    // When
    const message = warmFailureMessage(errors, 30);

    // Then
    assert.ok(message.startsWith("Pixel-diff warm-up: the fixtures page did not render:"), message);
    assert.ok(message.includes("#root did not render within 30 s"), message);
  });
});

describe("the dependency cache fingerprint", () => {
  test("Given Vite metadata with a hash, timestamps and two optimized dependencies When it is read Then the fingerprint holds the hash and the sorted names only", () => {
    // Given
    const metadata = JSON.stringify({
      hash: "abc123",
      browserHash: "def456",
      optimized: { "react-dom/client": { file: "react-dom_client.js" }, react: { file: "react.js" } },
      chunks: {},
    });

    // When
    const fingerprint = readFingerprint(metadata);

    // Then
    assert.deepEqual(fingerprint, { hash: "abc123", optimized: ["react", "react-dom/client"] });
  });
});
