import assert from "node:assert/strict";
import { describe, test } from "node:test";
import { cacheCheckReport, compareFingerprints, readFingerprint } from "./lib.mjs";

const metadata = (fields) =>
  JSON.stringify({
    hash: "abc123",
    configHash: "c1",
    lockfileHash: "l1",
    browserHash: "b1",
    optimized: { react: { src: "react/index.js", file: "react.js", fileHash: "f1", needsInterop: true } },
    chunks: {},
    ...fields,
  });

describe("the dependency cache check", () => {
  test("Given the same metadata before and after the tests When the check compares them Then it reports the cache unchanged and passes", () => {
    // Given
    const before = readFingerprint(metadata({}));
    const after = readFingerprint(metadata({}));

    // When
    const report = cacheCheckReport(compareFingerprints(before, after));

    // Then
    assert.equal(report.code, 0);
    assert.ok(report.lines.join("\n").includes("unchanged"), report.lines.join("\n"));
  });

  test("Given metadata that gained react-dom/client during the tests When the check compares them Then it fails and names react-dom/client for optimizeDeps.include", () => {
    // Given
    const before = readFingerprint(metadata({}));
    const after = readFingerprint(metadata({ optimized: { react: {}, "react-dom/client": {} } }));

    // When
    const report = cacheCheckReport(compareFingerprints(before, after));

    // Then
    const text = report.lines.join("\n");
    assert.equal(report.code, 1);
    assert.ok(text.includes("react-dom/client"), text);
    assert.ok(text.includes("optimizeDeps.include"), text);
  });

  test("Given metadata that lost a dependency during the tests When the fingerprints are compared Then the lost name is reported as removed and nothing as added", () => {
    // Given
    const before = readFingerprint(metadata({ optimized: { react: {}, "react-dom": {} } }));
    const after = readFingerprint(metadata({ optimized: { react: {} } }));

    // When
    const difference = compareFingerprints(before, after);

    // Then
    assert.deepEqual({ added: difference.added, removed: difference.removed }, { added: [], removed: ["react-dom"] });
  });

  test("Given metadata rewritten with a new browserHash and file hashes only When the check compares them Then it reports the cache unchanged and passes", () => {
    // Given
    const before = readFingerprint(metadata({}));
    const after = readFingerprint(
      metadata({ browserHash: "b2", optimized: { react: { src: "react/index.js", file: "react.js", fileHash: "f2", needsInterop: true } } }),
    );

    // When
    const report = cacheCheckReport(compareFingerprints(before, after));

    // Then
    assert.equal(report.code, 0);
  });

  test("Given metadata whose hash changed but whose dependency list did not When the check compares them Then it fails", () => {
    // Given
    const before = readFingerprint(metadata({}));
    const after = readFingerprint(metadata({ hash: "xyz789" }));

    // When
    const report = cacheCheckReport(compareFingerprints(before, after));

    // Then
    assert.equal(report.code, 1);
  });
});
