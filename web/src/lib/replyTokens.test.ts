import { describe, expect, it } from "vitest";
import { allTokens, firstUnit, parseReply } from "./replyTokens";

const words = (source: string, complete = true) => allTokens(parseReply(source, complete)).map((t) => t.text);

describe("parseReply tokens", () => {
  it("Given a sentence When tokenised Then each word keeps its trailing space and offsets are cumulative", () => {
    // Given
    const source = "Rivers carry water";

    // When
    const tokens = allTokens(parseReply(source, true));

    // Then
    expect(tokens.map((t) => [t.text, t.u0, t.weight])).toEqual([
      ["Rivers ", 0, 1],
      ["carry ", 1, 1],
      ["water", 2, 1],
    ]);
  });

  it("Given bold followed by a word When tokenised Then the space between has no weight and shares the next word's offset", () => {
    // Given
    const source = "**Q1** next";

    // When
    const tokens = allTokens(parseReply(source, true));

    // Then
    expect(tokens.map((t) => [t.text, t.style, t.u0, t.weight])).toEqual([
      ["Q1", "bold", 0, 1],
      [" ", "plain", 1, 0],
      ["next", "plain", 1, 1],
    ]);
  });

  it("Given an inline code run with spaces When tokenised Then it is one token", () => {
    // Given
    const source = "Run `npm test -- auth` now";

    // When
    const tokens = allTokens(parseReply(source, true));

    // Then
    expect(tokens.filter((t) => t.style === "code").map((t) => t.text)).toEqual(["npm test -- auth"]);
  });

  it("Given a fenced code block When tokenised Then each line is a token weighing its length over ten, at least one", () => {
    // Given
    const source = "```ts\nconst a = 1;\nx\n\nconst longer = compute(value);\n```";

    // When
    const parsed = parseReply(source, true);

    // Then
    const block = parsed.blocks[0];
    expect(block).toMatchObject({ kind: "code", lang: "ts" });
    expect(allTokens(parsed).map((t) => [t.text, t.weight])).toEqual([
      ["const a = 1;", 2],
      ["x", 1],
      ["", 1],
      ["const longer = compute(value);", 3],
    ]);
    expect(parsed.total).toBe(7);
  });

  it("Given an unsafe link When tokenised Then only its label remains", () => {
    // Given
    const source = "[click](javascript:void0) [ok](https://example.com/a)";

    // When
    const tokens = allTokens(parseReply(source, true));

    // Then
    expect(tokens.map((t) => [t.text, t.style, t.href])).toEqual([
      ["click", "plain", undefined],
      [" ", "plain", undefined],
      ["ok", "link", "https://example.com/a"],
    ]);
  });
});

describe("parseReply while the message is still arriving", () => {
  it("Given an unclosed bold When tokenised Then it stays in the buffer", () => {
    // Given
    const source = "Run **now";

    // When
    const open = words(source, false);

    // Then
    expect(open).toEqual(["Run "]);
  });

  it("Given a bold whose closer has arrived When tokenised Then its words are released", () => {
    // Given
    const source = "Run **now** please ";

    // When
    const closed = words(source, false);

    // Then
    expect(closed).toEqual(["Run ", "now", " ", "please "]);
  });

  it.each([
    ["an unclosed backtick", "Run `npm te", ["Run "]],
    ["a half-typed bold closer", "Run **now*", ["Run "]],
    ["a half-written link", "See [docs](https://exa", ["See "]],
    ["a label without its address", "See [docs]", ["See "]],
  ])("Given %s When tokenised Then nothing of it is released", (_name, source, expected) => {
    // Given
    const incomplete = false;

    // When
    const released = words(source, incomplete);

    // Then
    expect(released).toEqual(expected);
  });

  it("Given a last word without trailing space When tokenised Then the word is held back as it may still grow", () => {
    // Given
    const source = "Rivers carry wat";

    // When
    const released = words(source, false);

    // Then
    expect(released).toEqual(["Rivers ", "carry "]);
  });

  it("Given the same text once it is complete When tokenised Then the last word and any unclosed marker show as plain text", () => {
    // Given
    const source = "Rivers **carry";

    // When
    const released = words(source, true);

    // Then
    expect(released.join("")).toBe("Rivers **carry");
  });

  it("Given a code fence still being typed When tokenised Then the opener and the unfinished line are held back", () => {
    // Given
    const opener = "Look:\n\n```ts";
    const unfinishedLine = "```ts\nconst a = 1;\nconst b";

    // When
    const afterOpener = words(opener, false);
    const afterLine = words(unfinishedLine, false);

    // Then
    expect(afterOpener).toEqual(["Look:"]);
    expect(afterLine).toEqual(["const a = 1;"]);
  });

  it.each(["-", "- ", "##", "--", "`", "``"])("Given the line %j that may become a marker When tokenised Then it is held back", (line) => {
    // Given
    const source = `Intro.\n\n${line}`;

    // When
    const parsed = parseReply(source, false);

    // Then
    expect(parsed.blocks).toHaveLength(1);
  });

  it("Given a text that grows When tokenised at each step Then earlier tokens keep their text and offsets", () => {
    // Given
    const full = "Intro **bold** words.\n\n- one `two` three\n- four\n\n```\nlet x = 1;\n```\n\nEnd.";

    // When
    const snapshots = Array.from({ length: full.length + 1 }, (_, n) => allTokens(parseReply(full.slice(0, n), false)).map((t) => [t.text, t.u0] as const));

    // Then
    snapshots.slice(1).forEach((now, i) => {
      const before = snapshots[i] ?? [];
      expect(now.slice(0, before.length)).toEqual(before);
    });
  });
});

describe("parseReply blocks", () => {
  it("Given a heading, a list and a rule When parsed Then each is its own block", () => {
    // Given
    const source = "# Title\n\nIntro\n- a\n- b\n\n---\n\nEnd";

    // When
    const kinds = parseReply(source, true).blocks.map((b) => b.kind);

    // Then
    expect(kinds).toEqual(["h", "p", "ul", "hr", "p"]);
  });
});

const codeLines = (source: string, complete = true) => {
  const block = parseReply(source, complete).blocks.find((b) => b.kind === "code");
  return block?.kind === "code" ? block.lines.map((t) => t.text) : null;
};

describe("parseReply unsafe links", () => {
  it("Given a javascript link in a sentence When parsed as complete Then it is plain text without an href", () => {
    // Given
    const source = "see [x](javascript:alert(1))";

    // When
    const tokens = allTokens(parseReply(source, true));

    // Then
    expect(tokens.some((t) => t.style === "link")).toBe(false);
    expect(tokens.some((t) => t.href !== undefined)).toBe(false);
    expect(tokens.find((t) => t.text === "x")?.style).toBe("plain");
  });
});

describe("parseReply fenced code", () => {
  it("Given a block opened with four backticks When a three-backtick line appears Then it does not close the block", () => {
    // Given
    const source = "````\na\n```\nb\n````\nafter";

    // When
    const lines = codeLines(source);

    // Then
    expect(lines).toEqual(["a", "```", "b"]);
  });

  it("Given a block opened with backticks When a tilde fence appears Then it does not close the block", () => {
    // Given
    const source = "```\na\n~~~\nb\n```";

    // When
    const lines = codeLines(source);

    // Then
    expect(lines).toEqual(["a", "~~~", "b"]);
  });

  it("Given a block opened with backticks When a closer carries trailing text Then it does not close the block", () => {
    // Given
    const source = "```\na\n``` more\nb\n```";

    // When
    const lines = codeLines(source);

    // Then
    expect(lines).toEqual(["a", "``` more", "b"]);
  });

  it("Given a longer closing fence When parsed Then it closes the block", () => {
    // Given
    const source = "```\na\n`````\nafter";

    // When
    const parsed = parseReply(source, true);

    // Then
    expect(parsed.blocks.map((b) => b.kind)).toEqual(["code", "p"]);
  });

  it("Given a closing fence still arriving When parsed as incomplete Then the closer is not emitted as code", () => {
    // Given
    const source = "```\na\n``";

    // When
    const lines = codeLines(source, false);

    // Then
    expect(lines).toEqual(["a"]);
  });

  it("Given a fence opener still arriving after a paragraph When parsed as incomplete Then no code block exists yet", () => {
    // Given
    const source = "Text\n```ts";

    // When
    const parsed = parseReply(source, false);

    // Then
    expect(parsed.blocks.map((b) => b.kind)).toEqual(["p"]);
  });

  it("Given a backtick fence whose info string contains a backtick When parsed Then it is not a code block", () => {
    // Given
    const source = "```a`b";

    // When
    const parsed = parseReply(source, true);

    // Then
    expect(parsed.blocks.map((b) => b.kind)).toEqual(["p"]);
  });

  it("Given a tilde fence whose info string contains a backtick When parsed Then it is a code block", () => {
    // Given
    const source = "~~~a`b\nx\n~~~";

    // When
    const parsed = parseReply(source, true);

    // Then
    expect(parsed.blocks[0]).toMatchObject({ kind: "code", lang: "a`b" });
  });

  it("Given an info string with several words When parsed Then the lang is the first word", () => {
    // Given
    const source = "``` ts title=x\na\n```";

    // When
    const parsed = parseReply(source, true);

    // Then
    expect(parsed.blocks[0]).toMatchObject({ kind: "code", lang: "ts" });
  });

  it("Given an opener with no info string When parsed Then the lang is empty", () => {
    // Given
    const source = "```\na\n```";

    // When
    const parsed = parseReply(source, true);

    // Then
    expect(parsed.blocks[0]).toMatchObject({ kind: "code", lang: "" });
  });

  it("Given a fence opener right after a paragraph line When parsed Then the paragraph ends and later text is a new paragraph", () => {
    // Given
    const source = "one\n```\nx\n```\ntwo";

    // When
    const parsed = parseReply(source, true);

    // Then
    expect(parsed.blocks.map((b) => b.kind)).toEqual(["p", "code", "p"]);
  });
});

describe("parseReply streaming marker start", () => {
  it("Given a paragraph followed by a bare bullet marker When parsed as incomplete Then no list exists yet", () => {
    // Given
    const source = "Intro\n- ";

    // When
    const kinds = parseReply(source, false).blocks.map((b) => b.kind);

    // Then
    expect(kinds).toEqual(["p"]);
  });

  it("Given a paragraph followed by a bullet with text When parsed as incomplete Then the bullet starts a list", () => {
    // Given
    const source = "Intro\n- item";

    // When
    const kinds = parseReply(source, false).blocks.map((b) => b.kind);

    // Then
    expect(kinds).toEqual(["p", "ul"]);
  });
});

describe("parseReply headings and rules", () => {
  it("Given an open paragraph When a heading follows Then the paragraph is closed and the text after is new", () => {
    // Given
    const source = "a\n# H\nb";

    // When
    const kinds = parseReply(source, true).blocks.map((b) => b.kind);

    // Then
    expect(kinds).toEqual(["p", "h", "p"]);
  });

  it("Given an open list When a rule follows Then the list is closed and a later bullet starts a new list", () => {
    // Given
    const source = "- a\n---\n- b";

    // When
    const kinds = parseReply(source, true).blocks.map((b) => b.kind);

    // Then
    expect(kinds).toEqual(["ul", "hr", "ul"]);
  });

  it("Given an open paragraph When a rule follows Then the paragraph is closed", () => {
    // Given
    const source = "a\n---\nb";

    // When
    const kinds = parseReply(source, true).blocks.map((b) => b.kind);

    // Then
    expect(kinds).toEqual(["p", "hr", "p"]);
  });

  it("Given a heading still arriving with an unfinished tail When parsed as incomplete Then the unfinished tail is hidden", () => {
    // Given
    const source = "# Big ti";

    // When
    const released = allTokens(parseReply(source, false)).map((t) => t.text);

    // Then
    expect(released).toEqual(["Big "]);
  });

  it("Given a complete heading When parsed as incomplete with a later line Then its last word is shown", () => {
    // Given
    const source = "# Big ti\n\nnext ";

    // When
    const released = allTokens(parseReply(source, false)).map((t) => t.text);

    // Then
    expect(released).toEqual(["Big ", "ti", "next "]);
  });
});

describe("parseReply lists", () => {
  it("Given consecutive bullets When parsed Then they form one list with an item each", () => {
    // Given
    const source = "- a\n- b\n- c";

    // When
    const blocks = parseReply(source, true).blocks;

    // Then
    expect(blocks).toHaveLength(1);
    expect(blocks[0]).toMatchObject({ kind: "ul" });
    expect(blocks[0]?.kind === "ul" && blocks[0].items.map((i) => i[0]?.text)).toEqual(["a", "b", "c"]);
  });

  it("Given a list whose last item is still arriving When parsed as incomplete Then only that item's unfinished word is held back", () => {
    // Given
    const source = "- one \n- tw";

    // When
    const released = allTokens(parseReply(source, false)).map((t) => t.text);

    // Then
    expect(released).toEqual(["one "]);
  });

  it("Given a bullet after a paragraph When parsed Then it starts a new list", () => {
    // Given
    const source = "text\n- a";

    // When
    const kinds = parseReply(source, true).blocks.map((b) => b.kind);

    // Then
    expect(kinds).toEqual(["p", "ul"]);
  });
});

describe("allTokens and firstUnit", () => {
  it("Given only a rule When all tokens are listed Then the list is empty", () => {
    // Given
    const source = "---";

    // When
    const tokens = allTokens(parseReply(source, true));

    // Then
    expect(tokens).toEqual([]);
  });

  it("Given an empty code block When asked for its first unit Then it is null", () => {
    // Given
    const block = parseReply("```\n```", true).blocks[0];

    // When
    const unit = block && firstUnit(block);

    // Then
    expect(unit).toBeNull();
  });

  it("Given a rule after two words When asked for its first unit Then it is the rule's own offset", () => {
    // Given
    const block = parseReply("one two\n---", true).blocks[1];

    // When
    const unit = block && firstUnit(block);

    // Then
    expect(unit).toBe(2);
  });

  it("Given a paragraph after a word When asked for its first unit Then it is its first token's offset", () => {
    // Given
    const block = parseReply("# one\n\ntwo three", true).blocks[1];

    // When
    const unit = block && firstUnit(block);

    // Then
    expect(unit).toBe(1);
  });
});
