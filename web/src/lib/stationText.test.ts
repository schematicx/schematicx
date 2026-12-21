import { describe, expect, it } from "vitest";
import { stationFiles } from "../fixtures/oldDefinitions";
import { parseStation, serializeStation } from "./stationText";

describe("station text", () => {
  for (const key of ["core", "minimal"]) {
    for (const file of stationFiles(key)!.stations) {
      it(`Given the ${key} station ${file.name} When serialized and parsed Then its front matter and prompt come back equal`, () => {
        // Given
        const original = { frontMatter: file.frontMatter, prompt: file.prompt };

        // When
        const parsed = parseStation(serializeStation(original));

        // Then
        expect(parsed).toEqual(original);
      });
    }
  }

  it("Given a station file When serialized Then it is the front matter block followed by the prompt in key order", () => {
    // Given
    const file = { frontMatter: { workspace: "worktree", tools: ["Read", "Edit"], next: { pass: "merge", changes: "fix" }, max_visits: 3 }, prompt: "Do it.\n" };

    // When
    const text = serializeStation(file);

    // Then
    expect(text).toBe("---\nworkspace: worktree\ntools:\n  - Read\n  - Edit\nnext:\n  pass: merge\n  changes: fix\nmax_visits: 3\n---\nDo it.\n");
  });

  it("Given starts_on with an issue trigger of two labels, a schedule and manual When serialized and parsed Then the triggers come back equal in order", () => {
    // Given
    const original = {
      frontMatter: { starts_on: [{ issue: { labels: ["bugs", "factory:triage"] } }, { schedule: "0 6 * * 1" }, "manual"], time_limit_minutes: 10 },
      prompt: "Do it.\n",
    };

    // When
    const text = serializeStation(original);

    // Then
    expect(text).toContain('starts_on:\n  - {issue: {labels: [bugs, factory:triage]}}\n  - {schedule: 0 6 * * 1}\n  - manual\n');
    expect(parseStation(text)).toEqual(original);
  });

  it("Given front matter with inline lists, inline maps, quotes and booleans When parsed Then the values are typed", () => {
    // Given
    const text = '---\nentry: true\ntools: [Read, Grep]\nnext: { pass: merge, changes: fix }\nschedule: "0 9 * * *"\nretries: 2\n---\nBody\n';

    // When
    const parsed = parseStation(text);

    // Then
    expect(parsed).toEqual({
      frontMatter: { entry: true, tools: ["Read", "Grep"], next: { pass: "merge", changes: "fix" }, schedule: "0 9 * * *", retries: 2 },
      prompt: "Body\n",
    });
  });

  it("Given strings that look like numbers, booleans or contain colons When serialized and parsed Then they stay strings", () => {
    // Given
    const original = { frontMatter: { a: "12", b: "true", c: "x: y", d: "", e: ["1", "# not a comment"] }, prompt: "" };

    // When
    const parsed = parseStation(serializeStation(original));

    // Then
    expect(parsed).toEqual(original);
  });

  it("Given an unclosed list on line 3 When parsed Then the error names line 3", () => {
    // Given
    const text = "---\nrole: review\ntools: [Read, Grep\n---\nBody\n";

    // When
    const parsed = parseStation(text);

    // Then
    expect(parsed).toEqual({ error: { line: 3, message: "Unclosed list: expected a closing ]" } });
  });

  it("Given a file with no opening fence When parsed Then the error names line 1", () => {
    // Given
    const text = "role: review\n";

    // When
    const parsed = parseStation(text);

    // Then
    expect("error" in parsed && parsed.error.line).toBe(1);
  });

  it("Given front matter never closed When parsed Then the error names line 1", () => {
    // Given
    const text = "---\nrole: review\n";

    // When
    const parsed = parseStation(text);

    // Then
    expect("error" in parsed && parsed.error.line).toBe(1);
  });

  it("Given a line that is not key: value When parsed Then the error names that line", () => {
    // Given
    const text = "---\nrole: review\njust words\n---\n";

    // When
    const parsed = parseStation(text);

    // Then
    expect("error" in parsed && parsed.error.line).toBe(3);
  });

  it("Given a key given twice When parsed Then the error names the second line", () => {
    // Given
    const text = "---\nrole: review\nrole: merge\n---\n";

    // When
    const parsed = parseStation(text);

    // Then
    expect("error" in parsed && parsed.error.line).toBe(3);
  });

  it("Given a list of maps and a nested map When serialized and parsed Then they come back equal", () => {
    // Given
    const original = {
      frontMatter: { repos: [{ name: "a", tags: ["x", "y"] }], review: { on: { kind: "pr", n: 2 } } },
      prompt: "Body\n",
    };

    // When
    const parsed = parseStation(serializeStation(original));

    // Then
    expect(parsed).toEqual(original);
  });

  it("Given a block list of maps When parsed Then the error names the item's line", () => {
    // Given
    const text = "---\nrepos:\n  - name: x\n---\n";

    // When
    const parsed = parseStation(text);

    // Then
    expect("error" in parsed && parsed.error.line).toBe(3);
  });

  it("Given a block scalar value When parsed Then the error names its line", () => {
    // Given
    const text = "---\nrole: review\nschedule: |\n---\n";

    // When
    const parsed = parseStation(text);

    // Then
    expect("error" in parsed && parsed.error.line).toBe(3);
  });

  const frontMatterOf = (text: string) => {
    const parsed = parseStation(text);
    return "error" in parsed ? parsed : parsed.frontMatter;
  };
  const errorOf = (text: string) => {
    const parsed = parseStation(text);
    return "error" in parsed ? parsed.error : null;
  };
  const doc = (...lines: string[]) => `---\n${lines.join("\n")}\n---\nBody\n`;

  describe("serializing scalars", () => {
    it.each([
      ["empty", "", '""'],
      ["padded", " pad ", '" pad "'],
      ["true", "true", '"true"'],
      ["null", "null", '"null"'],
      ["tilde", "~", '"~"'],
      ["numeric", "42", '"42"'],
      ["leading indicator", "-x", '"-x"'],
      ["colon and space", "a: b", '"a: b"'],
      ["space and hash", "a #b", '"a #b"'],
      ["trailing colon", "a:", '"a:"'],
      ["newline", "a\nb", '"a\\nb"'],
    ])("Given a %s string value When serialized Then it is written in double quotes", (_name, value, written) => {
      // Given
      const file = { frontMatter: { v: value }, prompt: "" };

      // When
      const text = serializeStation(file);

      // Then
      expect(text).toBe(`---\nv: ${written}\n---\n`);
      expect(parseStation(text)).toEqual(file);
    });

    it("Given a plain word value When serialized Then it is written without quotes", () => {
      // Given
      const file = { frontMatter: { v: "hello world" }, prompt: "" };

      // When
      const text = serializeStation(file);

      // Then
      expect(text).toBe("---\nv: hello world\n---\n");
    });

    it("Given null and undefined values When serialized Then both are written as null", () => {
      // Given
      const file = { frontMatter: { a: null, b: undefined }, prompt: "" };

      // When
      const text = serializeStation(file);

      // Then
      expect(text).toBe("---\na: null\nb: null\n---\n");
    });

    it("Given a list holding a nested list and a map When serialized Then they are written in flow style and read back equal", () => {
      // Given
      const file = { frontMatter: { l: [[1, 2], { k: "v", n: [true, null] }] }, prompt: "" };

      // When
      const text = serializeStation(file);

      // Then
      expect(text).toBe("---\nl:\n  - [1, 2]\n  - {k: v, n: [true, null]}\n---\n");
      expect(parseStation(text)).toEqual(file);
    });

    it("Given a flow map with a key that is not a plain word When serialized Then the key is quoted and reads back", () => {
      // Given
      const file = { frontMatter: { l: [{ "a b": 1, "x:y": 2 }] }, prompt: "" };

      // When
      const text = serializeStation(file);

      // Then
      expect(text).toBe('---\nl:\n  - {"a b": 1, "x:y": 2}\n---\n');
      expect(parseStation(text)).toEqual(file);
    });

    it("Given an empty list and an empty map When serialized Then they are written as [] and {} and read back", () => {
      // Given
      const file = { frontMatter: { a: [], b: {} }, prompt: "" };

      // When
      const text = serializeStation(file);

      // Then
      expect(text).toBe("---\na: []\nb: {}\n---\n");
      expect(parseStation(text)).toEqual(file);
    });

    it("Given a map of values that need quoting When serialized Then it is written in block style and read back", () => {
      // Given
      const file = { frontMatter: { next: { pass: "true", changes: "a: b", n: 3 } }, prompt: "" };

      // When
      const text = serializeStation(file);

      // Then
      expect(text).toBe('---\nnext:\n  pass: "true"\n  changes: "a: b"\n  n: 3\n---\n');
      expect(parseStation(text)).toEqual(file);
    });
  });

  describe("flow parsing", () => {
    it('Given a list written as tags: [a, "b, c"] When parsed Then it holds the two items a and b, c', () => {
      // Given
      const text = doc('tags: [a, "b, c"]');

      // When
      const front = frontMatterOf(text);

      // Then
      expect(front).toEqual({ tags: ["a", "b, c"] });
    });

    it("Given a list with commas inside nested brackets When parsed Then the nested items stay together", () => {
      // Given
      const text = doc("tags: [[a, b], {k: v, w: x}, c]");

      // When
      const front = frontMatterOf(text);

      // Then
      expect(front).toEqual({ tags: [["a", "b"], { k: "v", w: "x" }, "c"] });
    });

    it("Given a list with an unclosed quote on line 2 When parsed Then the error is Unclosed quote on line 2", () => {
      // Given
      const text = doc('tags: [a, "b]');

      // When
      const error = errorOf(text);

      // Then
      expect(error).toEqual({ line: 2, message: "Unclosed quote" });
    });

    it.each([
      ["double", 'name: "abc'],
      ["single", "name: 'abc"],
    ])("Given a %s-quoted value that is never closed When parsed Then the error is Unclosed quote", (_name, line) => {
      // Given
      const text = doc(line);

      // When
      const error = errorOf(text);

      // Then
      expect(error).toEqual({ line: 2, message: "Unclosed quote" });
    });

    it("Given a map that is never closed on line 3 When parsed Then the error is Unclosed map on line 3", () => {
      // Given
      const text = doc("a: 1", "next: {pass: merge");

      // When
      const error = errorOf(text);

      // Then
      expect(error).toEqual({ line: 3, message: "Unclosed map: expected a closing }" });
    });

    it.each([
      ["has no colon", "next: {pass}"],
      ["starts with a colon", "next: {: merge}"],
    ])("Given a map pair that %s When parsed Then the error asks for key: value", (_name, line) => {
      // Given
      const text = doc(line);

      // When
      const error = errorOf(text);

      // Then
      expect(error).toEqual({ line: 2, message: "Expected key: value inside the braces" });
    });

    it("Given a map with a colon inside a quoted key When parsed Then the colon is not the separator", () => {
      // Given
      const text = doc('next: {"a:b": 1}');

      // When
      const front = frontMatterOf(text);

      // Then
      expect(front).toEqual({ next: { "a:b": 1 } });
    });

    it("Given a single-quoted value with a doubled quote When parsed Then it reads as one quote", () => {
      // Given
      const text = doc("name: 'it''s'");

      // When
      const front = frontMatterOf(text);

      // Then
      expect(front).toEqual({ name: "it's" });
    });

    it("Given a double-quoted value with an invalid escape When parsed Then the raw inner text is kept", () => {
      // Given
      const text = doc('name: "a\\qb"');

      // When
      const front = frontMatterOf(text);

      // Then
      expect(front).toEqual({ name: "a\\qb" });
    });

    it("Given a plain value with a trailing comment When parsed Then the comment is dropped", () => {
      // Given
      const text = doc("name: value # note");

      // When
      const front = frontMatterOf(text);

      // Then
      expect(front).toEqual({ name: "value" });
    });

    it("Given true, false, null, ~ and numbers When parsed Then each keeps its type", () => {
      // Given
      const text = doc("a: true", "b: false", "c: null", "d: ~", "e: 3", "f: -1.5");

      // When
      const front = frontMatterOf(text);

      // Then
      expect(front).toEqual({ a: true, b: false, c: null, d: null, e: 3, f: -1.5 });
    });
  });

  describe("block parsing", () => {
    it("Given a key with nothing under it When parsed Then its value is null", () => {
      // Given
      const text = doc("a:", "b: 1");

      // When
      const front = frontMatterOf(text);

      // Then
      expect(front).toEqual({ a: null, b: 1 });
    });

    it("Given a block whose lines are indented differently When parsed Then the error is Unexpected indent on that line", () => {
      // Given
      const text = doc("tools:", "  - a", "    - b");

      // When
      const error = errorOf(text);

      // Then
      expect(error).toEqual({ line: 4, message: "Unexpected indent" });
    });

    it("Given a block list with a line missing its dash When parsed Then the error asks for a list item", () => {
      // Given
      const text = doc("tools:", "  - a", "  b");

      // When
      const error = errorOf(text);

      // Then
      expect(error).toEqual({ line: 4, message: "Expected a list item starting with -" });
    });

    it("Given a map inside a block list item When parsed Then the error says it is not supported in block style", () => {
      // Given
      const text = doc("repos:", "  - name: x");

      // When
      const error = errorOf(text);

      // Then
      expect(error).toEqual({
        line: 3,
        message: "A map inside a list is not supported in block style; write it as { key: value }",
      });
    });

    it("Given a block map with a key given twice When parsed Then the error names the key and its line", () => {
      // Given
      const text = doc("next:", "  pass: merge", "  pass: fix");

      // When
      const error = errorOf(text);

      // Then
      expect(error).toEqual({ line: 4, message: "Duplicate key pass" });
    });

    it("Given a block map line that is not key: value When parsed Then the error names that line", () => {
      // Given
      const text = doc("next:", "  pass: merge", "  just words");

      // When
      const error = errorOf(text);

      // Then
      expect(error).toEqual({ line: 4, message: "Expected key: value" });
    });

    it("Given blank and comment lines inside a block list When parsed Then they are skipped", () => {
      // Given
      const text = doc("tools:", "  - a", "", "  # note", "  - b");

      // When
      const front = frontMatterOf(text);

      // Then
      expect(front).toEqual({ tools: ["a", "b"] });
    });
  });

  describe("document structure", () => {
    it("Given text indented at the top level of the front matter When parsed Then the error is Unexpected indent on its line", () => {
      // Given
      const text = doc("  a: 1");

      // When
      const error = errorOf(text);

      // Then
      expect(error).toEqual({ line: 2, message: "Unexpected indent" });
    });

    it("Given a top-level key given twice When parsed Then the error names the key and its line", () => {
      // Given
      const text = doc("a: 1", "a: 2");

      // When
      const error = errorOf(text);

      // Then
      expect(error).toEqual({ line: 3, message: "Duplicate key a" });
    });

    it("Given a top-level line that is not key: value When parsed Then the error names that line", () => {
      // Given
      const text = doc("a: 1", "just words");

      // When
      const error = errorOf(text);

      // Then
      expect(error).toEqual({ line: 3, message: "Expected key: value" });
    });

    it("Given a missing opening fence When parsed Then the error is on line 1 with its message", () => {
      // Given
      const text = "role: review\n";

      // When
      const error = errorOf(text);

      // Then
      expect(error).toEqual({ line: 1, message: "The file must start with --- (front matter)" });
    });

    it("Given front matter that is never closed When parsed Then the error is on line 1 with its message", () => {
      // Given
      const text = "---\nrole: review\n";

      // When
      const error = errorOf(text);

      // Then
      expect(error).toEqual({ line: 1, message: "Front matter is not closed with ---" });
    });

    it.each(["|", ">"])("Given a %s block scalar When parsed Then the error says block text is not supported", (indicator) => {
      // Given
      const text = doc(`schedule: ${indicator}`);

      // When
      const error = errorOf(text);

      // Then
      expect(error).toEqual({ line: 2, message: "Block text (| or >) is not supported; write the value on one line" });
    });

    it("Given a prompt that contains a later --- line When parsed Then the prompt keeps it", () => {
      // Given
      const text = "---\na: 1\n---\nBody\n---\nmore\n";

      // When
      const parsed = parseStation(text);

      // Then
      expect(parsed).toEqual({ frontMatter: { a: 1 }, prompt: "Body\n---\nmore\n" });
    });

    it("Given input that is not text When parsed Then the unexpected error is thrown, not returned as a line error", () => {
      // Given
      // oxlint-disable-next-line typescript/no-unsafe-type-assertion -- input that is not text is what this test feeds in
      const notText = undefined as unknown as string;

      // When
      const parse = () => parseStation(notText);

      // Then
      expect(parse).toThrow(TypeError);
    });
  });
});
