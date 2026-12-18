import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { Markdown, ReplyBlocks, type ReplyView } from "./markdown";
import { parseReply } from "./replyTokens";

function renderPartial(source: string, view: Partial<ReplyView>) {
  const parsed = parseReply(source, true);
  const full: ReplyView = { cut: Infinity, total: parsed.total, animate: false, frozenU: Infinity, ...view };
  return render(<ReplyBlocks parsed={parsed} view={full} />).container;
}

const codeLines = (c: HTMLElement) => [...c.querySelectorAll(".codeline")].map((l) => l.textContent);

describe("Markdown", () => {
  it("Given an https link When rendered Then it opens in a new tab without opener access", () => {
    // Given
    const source = "See [PR #47](https://github.com/acme/x/pull/47).";

    // When
    const { container } = render(<Markdown source={source} />);

    // Then
    const link = container.querySelector("a");
    expect(link?.getAttribute("href")).toBe("https://github.com/acme/x/pull/47");
    expect(link?.getAttribute("target")).toBe("_blank");
    expect(link?.getAttribute("rel")).toBe("noopener noreferrer");
  });

  it.each(["javascript:void0", "data:text/html,x", "vbscript:x", "//evil.example", "ftp://x.example/f"])(
    "Given a link to %s When rendered Then only its text shows and nothing is clickable",
    (href) => {
      // Given
      const source = `[click me](${href})`;

      // When
      const { container } = render(<Markdown source={source} />);

      // Then
      expect(container.querySelector("a")).toBeNull();
      expect(container.textContent).toBe("click me");
    },
  );

  it("Given HTML in the text When rendered Then it appears as text and no element is created", () => {
    // Given
    const source = '<img src=x onerror="alert(1)"> and <script>x</script>';

    // When
    const { container } = render(<Markdown source={source} />);

    // Then
    expect(container.querySelector("img, script")).toBeNull();
    expect(container.textContent).toContain('<img src=x onerror="alert(1)">');
  });

  it("Given bold, code, a list and a rule When rendered Then each becomes its element", () => {
    // Given
    const source = "**Bold** and `code`\n\n- one\n- two\n\n---\n\nlast";

    // When
    const { container } = render(<Markdown source={source} />);

    // Then
    expect(container.querySelector("strong")?.textContent).toBe("Bold");
    expect(container.querySelector("code")?.textContent).toBe("code");
    expect(container.querySelectorAll("li")).toHaveLength(2);
    expect(container.querySelector("hr")).not.toBeNull();
  });

  it("Given a heading When rendered Then it is a heading, while an image and a quote stay plain text", () => {
    // Given
    const source = "# Title\n\n![alt](https://x.example/a.png)\n\n> quote";

    // When
    const { container } = render(<Markdown source={source} />);

    // Then
    expect(container.querySelector("h3")?.textContent).toBe("Title");
    expect(container.innerHTML).not.toMatch(/<h1|<img|<blockquote/);
  });

  it("Given a fenced code block with a label When rendered Then its lines show verbatim inside a framed block", () => {
    // Given
    const source = "Run:\n\n```sh\nnpm test\n  --watch <b>\n```\n\nDone";

    // When
    const { container } = render(<Markdown source={source} />);

    // Then
    expect(container.querySelector(".codelabel")?.textContent).toBe("sh");
    expect([...container.querySelectorAll(".codeline")].map((l) => l.textContent)).toEqual(["npm test", "  --watch <b>"]);
    expect(container.querySelector("b")).toBeNull();
    expect(container.querySelectorAll("p")).toHaveLength(2);
  });

  it("Given a single newline inside a paragraph When rendered Then it becomes a line break", () => {
    // Given
    const source = "one\ntwo";

    // When
    const { container } = render(<Markdown source={source} />);

    // Then
    expect(container.querySelectorAll("br")).toHaveLength(1);
  });

  it.each(["**bold", "[label](https://exa", "[label](", "[label", "`code", "---x"])(
    "Given the unfinished Markdown %j When rendered Then it shows as the same text without a link or emphasis",
    (source) => {
      // Given
      const element = <Markdown source={source} />;

      // When
      const { container } = render(element);

      // Then
      expect(container.querySelector("a, strong, code")).toBeNull();
      expect(container.textContent).toBe(source);
    },
  );

  it("Given a list whose last item is half bold When rendered Then the items show and the half is plain text", () => {
    // Given
    const source = "- one\n- **tw";

    // When
    const { container } = render(<Markdown source={source} />);

    // Then
    expect([...container.querySelectorAll("li")].map((li) => li.textContent)).toEqual(["one", "**tw"]);
    expect(container.querySelector("strong")).toBeNull();
  });

  describe("partial reveal", () => {
    it("Given a rule past the reveal position When rendered Then no rule shows", () => {
      // Given
      const source = "one\n\n---\n\ntwo";
      const view = { cut: 1 };

      // When
      const c = renderPartial(source, view);

      // Then
      expect(c.querySelector("hr")).toBeNull();
      expect(c.textContent).toBe("one");
    });

    it("Given a heading past the reveal position When rendered Then no heading shows", () => {
      // Given
      const source = "one\n\n# Title";
      const view = { cut: 1 };

      // When
      const c = renderPartial(source, view);

      // Then
      expect(c.querySelector("h3")).toBeNull();
      expect(c.textContent).toBe("one");
    });

    it("Given a paragraph past the reveal position When rendered Then only the earlier paragraph shows", () => {
      // Given
      const source = "one\n\ntwo three";
      const view = { cut: 1 };

      // When
      const c = renderPartial(source, view);

      // Then
      expect(c.querySelectorAll("p")).toHaveLength(1);
      expect(c.textContent).toBe("one");
    });

    it("Given a three-line paragraph and a reveal position inside it When rendered Then later lines get no break or text", () => {
      // Given
      const source = "one\ntwo\nthree";
      const view = { cut: 2 };

      // When
      const c = renderPartial(source, view);

      // Then
      expect(c.querySelectorAll("br")).toHaveLength(1);
      expect(c.textContent).toBe("onetwo");
    });

    it("Given a three-item list and a reveal position between items When rendered Then only the earlier items exist", () => {
      // Given
      const source = "- a\n- b\n- c";
      const view = { cut: 2 };

      // When
      const c = renderPartial(source, view);

      // Then
      expect([...c.querySelectorAll("li")].map((li) => li.textContent)).toEqual(["a", "b"]);
    });

    it("Given a list whose first item is past the reveal position When rendered Then no list shows", () => {
      // Given
      const source = "intro\n\n- a";
      const view = { cut: 1 };

      // When
      const c = renderPartial(source, view);

      // Then
      expect(c.querySelector("ul")).toBeNull();
      expect(c.textContent).toBe("intro");
    });

    it("Given a code block past the reveal position When rendered Then no code block shows", () => {
      // Given
      const source = "intro\n\n```\nx\n```";
      const view = { cut: 1 };

      // When
      const c = renderPartial(source, view);

      // Then
      expect(c.querySelector(".codeblock")).toBeNull();
      expect(c.textContent).toBe("intro");
    });

    it("Given a code block and a reveal position inside it When rendered Then later lines are omitted", () => {
      // Given
      const source = "```\nl1\nl2\nl3\n```";
      const view = { cut: 2 };

      // When
      const c = renderPartial(source, view);

      // Then
      expect(codeLines(c)).toEqual(["l1", "l2"]);
    });

    it("Given a code block with an empty line When rendered Then the empty line is a single non-breaking space", () => {
      // Given
      const source = "```\na\n\nb\n```";
      const view = {};

      // When
      const c = renderPartial(source, view);

      // Then
      expect(codeLines(c)).toEqual(["a", "\u00a0", "b"]);
    });

    it("Given the reveal position has reached the total When a trailing rule lies at that position Then it shows", () => {
      // Given
      const total = parseReply("one\n\n---", true).total;

      // When
      const c = renderPartial("one\n\n---", { cut: total, total });

      // Then
      expect(c.querySelector("hr")).not.toBeNull();
    });
  });

  describe("animation", () => {
    it("Given an animating list and a frozen offset between items When rendered Then only items at or past it get block-in", () => {
      // Given
      const source = "- a\n- b";
      const view = { animate: true, frozenU: 1 };

      // When
      const c = renderPartial(source, view);

      // Then
      expect([...c.querySelectorAll("li")].map((li) => li.classList.contains("block-in"))).toEqual([false, true]);
    });

    it("Given a list and animation off When rendered Then no item gets block-in", () => {
      // Given
      const source = "- a\n- b";
      const view = { animate: false, frozenU: 0 };

      // When
      const c = renderPartial(source, view);

      // Then
      expect(c.querySelector(".block-in")).toBeNull();
    });

    it("Given an animating code block past the frozen offset When rendered Then it gets block-in", () => {
      // Given
      const source = "intro\n\n```\nx\n```";
      const view = { animate: true, frozenU: 1 };

      // When
      const c = renderPartial(source, view);

      // Then
      expect(c.querySelector(".codeblock")?.classList.contains("block-in")).toBe(true);
    });

    it("Given an animating code block below the frozen offset When rendered Then it does not get block-in", () => {
      // Given
      const source = "intro\n\n```\nx\n```";
      const view = { animate: true, frozenU: 2 };

      // When
      const c = renderPartial(source, view);

      // Then
      expect(c.querySelector(".codeblock")?.classList.contains("block-in")).toBe(false);
    });

    it("Given animating text with a frozen offset When rendered Then earlier words are still and later words animate", () => {
      // Given
      const source = "one two three";
      const view = { animate: true, frozenU: 1 };

      // When
      const c = renderPartial(source, view);

      // Then
      expect([...c.querySelectorAll("span")].map((s) => s.className)).toEqual(["tok still", "tok", "tok"]);
    });

    it("Given animation off When text is rendered Then every word is still", () => {
      // Given
      const source = "one two";
      const view = { animate: false, frozenU: 0 };

      // When
      const c = renderPartial(source, view);

      // Then
      expect([...c.querySelectorAll("span")].map((s) => s.className)).toEqual(["tok still", "tok still"]);
    });
  });
});
