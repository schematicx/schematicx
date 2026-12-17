import { readdirSync, readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, test } from "vitest";
import { parseStation, serializeStation, type StationText } from "./stationText";

const EXAMPLES = path.resolve(import.meta.dirname, "../../../examples");

function stationFiles(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) return stationFiles(full);
    return path.basename(dir) === "stations" && entry.name.endsWith(".md") ? [full] : [];
  });
}

const parsed = (text: string): StationText => {
  const result = parseStation(text);
  if ("error" in result) throw new Error(`line ${result.error.line}: ${result.error.message}`);
  return result;
};

const EXAMPLE_FILES = stationFiles(EXAMPLES).map((file) => [path.relative(EXAMPLES, file), readFileSync(file, "utf8")] as const);

test("Given the examples folder When listing its station files Then there are some to round-trip", () => {
  // Given the examples folder
  // When listing its station files
  const count = EXAMPLE_FILES.length;

  // Then there is at least one
  expect(count).toBeGreaterThan(0);
});

describe.each(EXAMPLE_FILES)("%s", (_name, text) => {
  test("Given an example station file When it is written back and read again Then the front matter and prompt are the same", () => {
    // Given the file as read
    const station = parsed(text);

    // When it is written back and read again
    const again = parsed(serializeStation(station));

    // Then its front matter and prompt are the same
    expect(again).toEqual(station);
  });

  test("Given an example station file When reading it Then the prompt is the text after the closing fence", () => {
    // Given the file's text after its second --- line
    const lines = text.split("\n");
    const close = lines.indexOf("---", 1);

    // When reading it
    const station = parsed(text);

    // Then the prompt is that text
    expect(station.prompt).toBe(lines.slice(close + 1).join("\n"));
  });
});

test("Given the examples' review station When reading it Then its flow lists and maps become arrays and objects", () => {
  // Given the review station's front matter as written in examples/full
  const text = "---\ntools: [read_pr]\nnext: { pass: merge, changes: build }\nprovider: codex\nmax_visits: 3\n---\nReview.\n";

  // When reading it
  const station = parsed(text);

  // Then each value has its JSON shape
  expect(station.frontMatter).toEqual({ tools: ["read_pr"], next: { pass: "merge", changes: "build" }, provider: "codex", max_visits: 3 });
});

test("Given front matter in another order When writing it Then the keys follow docs/definition.md and others come last", () => {
  // Given keys out of the documented order, and one the document does not name
  const station = { frontMatter: { custom: "x", max_visits: 2, next: "end", starts_on: { label: "ready" }, model: "m", provider: "codex" }, prompt: "Go.\n" };

  // When writing it
  const text = serializeStation(station);

  // Then the documented keys come in their order, in flow style
  expect(text).toBe("---\nstarts_on: { label: ready }\nnext: end\nmodel: m\nprovider: codex\nmax_visits: 2\ncustom: x\n---\nGo.\n");
});

test("Given values YAML would read as something else When writing them Then they are quoted and read back the same", () => {
  // Given a schedule macro, a number-like string, a string with a comma and an empty one
  const station = { frontMatter: { starts_on: { schedule: "@hourly", label: "1" }, tools: ["a, b", ""] }, prompt: "" };

  // When writing and reading back
  const again = parsed(serializeStation(station));

  // Then the values are unchanged
  expect(again).toEqual(station);
});

test("Given front matter that is never closed When reading it Then the error names line 1", () => {
  // Given a file whose front matter has no closing fence
  const text = "---\nnext: end\nThe prompt.";

  // When reading it
  const result = parseStation(text);

  // Then the error is on line 1
  expect(result).toEqual({ error: { line: 1, message: "Front matter is not closed with ---" } });
});

test("Given a line that is not key: value When reading it Then the error names that line", () => {
  // Given a third line without a colon
  const text = "---\nnext: end\nnonsense\n---\n";

  // When reading it
  const result = parseStation(text);

  // Then the error is on line 3
  expect(result).toEqual({ error: { line: 3, message: "Expected key: value" } });
});
