import { describe, expect, it } from "vitest";
import { readStyles } from "./test/readStyles";

const css = readStyles();

// The body of the first rule whose selector list is exactly `selector`.
function block(source: string, selector: string): string {
  const start = source.indexOf(`${selector} {`);
  if (start < 0) throw new Error(`no rule for ${selector}`);
  return source.slice(source.indexOf("{", start) + 1, source.indexOf("\n}", start));
}

const names = (body: string) => [...body.matchAll(/^\s*(--[\w-]+):/gm)].map((m) => m[1]!).sort();
const dark = block(css, ':root,\n:root[data-theme="dark"]');
const light = block(css, ':root[data-theme="light"]');
const TAB_COLUMN = ".list-page.pr-page,\n.list-page.is-page,\n.list-page.ac-page,\n.list-page.us-page,\n.list-page.ib-page";

describe("theme tokens", () => {
  it("Given the dark and light token sets When compared Then they define the same names", () => {
    expect(names(light)).toEqual(names(dark));
  });

  it("Given the handoff's accent colour When read in either theme Then it is the same lime", () => {
    expect(dark).toContain("--need-dot: oklch(0.86 0.18 125)");
    expect(light).toContain("--need-dot: oklch(0.86 0.18 125)");
  });

  it.each([
    ["--bg-page", "oklch(0.195 0.002 250)", "oklch(0.985 0.002 250)"],
    ["--t1", "oklch(0.94 0.002 250)", "oklch(0.06 0.002 250)"],
    ["--hair", "oklch(0.335 0.002 250)", "oklch(0.845 0.002 250)"],
    ["--fail-dot", "oklch(0.68 0.16 25)", "oklch(0.56 0.16 25)"],
    ["--run-dot", "oklch(0.72 0.12 215)", "oklch(0.6 0.12 215)"],
    ["--pr-open", "oklch(0.78 0.12 150)", "oklch(0.66 0.12 150)"],
    ["--pr-merged", "oklch(0.72 0.12 300)", "oklch(0.6 0.12 300)"],
    ["--chip-active", "oklch(0.285 0.002 250)", "oklch(0.96 0.002 250)"],
    ["--tree-line", "oklch(0.395 0.003 250)", "oklch(0.785 0.003 250)"],
  ])("Given %s When resolved Then dark and light match the handoff table", (name, darkValue, lightValue) => {
    expect(dark).toContain(`${name}: ${darkValue};`);
    expect(light).toContain(`${name}: ${lightValue};`);
  });

  it("Given the stylesheet When scanned outside the token blocks Then no colour literal remains", () => {
    const rest = css.replace(dark, "").replace(light, "");

    expect(rest.match(/oklch\(|#[0-9a-fA-F]{3,8}\b/g)).toBeNull();
  });
});

describe("the Timeline rows", () => {
  it("Given the duration and name rules When read Then durations grow, failures are red and finished names are quiet", () => {
    expect(block(css, ".tl-when,\n.tl-dur")).toContain("min-width: 84px;");
    expect(block(css, ".tl-dur.failed")).toContain("color: var(--fail-ink);");
    expect(block(css, ".tl-row.done .tl-name")).toContain("font-weight: 400;");
    expect(block(css, ".tl-row.done .tl-name")).toContain("color: var(--done-ink);");
    expect(block(css, ".tl-name")).toContain("font-weight: 500;");
  });

  it.each([
    ["--fail-ink", "oklch(0.84 0.08 25)", "oklch(0.44 0.08 25)"],
    ["--done-ink", "oklch(0.66 0.003 250)", "oklch(0.4 0.003 250)"],
  ])("Given %s When resolved Then dark and light match the Timeline colours", (name, darkValue, lightValue) => {
    expect(dark).toContain(`${name}: ${darkValue};`);
    expect(light).toContain(`${name}: ${lightValue};`);
  });
});

describe("the Issues tree", () => {
  it("Given the row inset When read Then the PR rows and the section head share a 4px inset", () => {
    expect(block(css, ".link-section")).toContain("--row-inset: 4px;");
    expect(block(css, ".link-row")).toContain("padding: 11px var(--row-inset);");
    expect(block(css, ".link-section .section-head")).toContain("var(--row-inset)");
  });

  it("Given the row rules When read Then the parent sits at the inset and sub-issues 28px further, in the right weights", () => {
    expect(block(css, ".link-row.issue-parent")).toContain("padding-left: var(--row-inset);");
    expect(block(css, ".link-row.issue-parent .link-text")).toContain("font-weight: 600;");
    expect(block(css, ".link-row.issue-sub")).toContain("padding-left: calc(var(--row-inset) + 28px);");
    expect(block(css, ".link-row.issue-sub")).toContain("position: relative;");
    expect(block(css, ".link-row.issue-sub .link-text")).toContain("font-weight: 400;");
  });

  it("Given the tree line rules When read Then the vertical line is full height except on the last row and the elbow is 14px", () => {
    const vertical = block(css, ".tree-v");
    expect(vertical).toContain("left: calc(var(--row-inset) + 7px);");
    expect(vertical).toContain("height: 100%;");
    expect(vertical).toContain("width: 1px;");
    expect(block(css, ".issue-sub.last .tree-v")).toContain("height: 50%;");
    const elbow = block(css, ".tree-h");
    expect(elbow).toContain("left: calc(var(--row-inset) + 7px);");
    expect(elbow).toContain("width: 14px;");
    expect(elbow).toContain("top: 50%;");
    expect(elbow).toContain("height: 1px;");
  });

  it("Given the muting rule When read Then it only applies to the Pull requests section", () => {
    expect(css).toContain(".link-section.pulls .link-row.finished .link-text {");
    expect(css).not.toMatch(/^\.link-row\.finished/m);
  });

  it("Given rows without a link When styled Then they have a default cursor and only links get the hover background", () => {
    expect(block(css, ".link-row")).toContain("cursor: default;");
    expect(block(css, "a.link-row")).toContain("cursor: pointer;");
    expect(block(css, "a.link-row:hover")).toContain("background: var(--row-hov);");
    expect(css).not.toMatch(/^\.link-row:hover/m);
  });
});

describe("the Pull requests page", () => {
  it.each([
    [".list-glyph.pr-needs-you", "--pr-open"],
    [".list-glyph.pr-in-review", "--pr-open"],
    [".list-glyph.pr-merged", "--pr-merged"],
  ])("Given the %s rule When read Then its colour is the %s token that both themes define", (selector, token) => {
    // Given
    const rule = block(css, selector);

    // When
    const colour = /color: var\((--[\w-]+)\);/.exec(rule)?.[1];

    // Then
    expect([colour, names(dark).includes(token), names(light).includes(token)]).toEqual([token, true, true]);
  });

  it("Given the Pull requests modifier When read Then it shares the 700px centred column with Work items and Activity", () => {
    // When
    const column = block(css, TAB_COLUMN);

    // Then
    expect(column).toContain("max-width: 700px;");
    expect(column).toContain("margin: 0 max(clamp(0px, (100% - 280px) / 2, 16px), (100% - 700px) / 2);");
  });
});

describe("the list pages", () => {
  it("Given the page rule When read Then it does not hide the content that overflows it", () => {
    // When
    const page = block(css, ".page");

    // Then
    expect(page).not.toContain("overflow: hidden");
  });

  it("Given the Work items modifier When read Then its column is at most 700px and centred by the clamp margin", () => {
    // When
    const workItems = block(css, TAB_COLUMN);

    // Then
    expect(workItems).toContain("max-width: 700px;");
    expect(workItems).toContain("margin: 0 max(clamp(0px, (100% - 280px) / 2, 16px), (100% - 700px) / 2);");
  });

  it("Given the Inbox modifier When read Then it shares the 700px centred column with Work items and Pull requests", () => {
    // When
    const column = block(css, TAB_COLUMN);

    // Then
    expect(TAB_COLUMN).toContain(".list-page.ib-page");
    expect(column).toContain("max-width: 700px;");
    expect(column).toContain("margin: 0 max(clamp(0px, (100% - 280px) / 2, 16px), (100% - 700px) / 2);");
  });

  it("Given the rules that reach a plain .list-page When read Then they keep the 880px column and none sets 700px", () => {
    // Given
    const rules = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map(([, selector = "", body = ""]) => ({ selector: selector.trim(), body }));

    // When
    const plain = rules.filter((rule) => /\.list-page(?![\w.-])/.test(rule.selector));

    // Then
    expect(block(css, ".list-page")).toContain("max-width: 880px;");
    expect(plain.filter((rule) => rule.body.includes("700px")).map((rule) => rule.selector)).toEqual([]);
  });
});

describe("motion", () => {
  it("Given the keyframes When read Then runPulse draws its ring from the theme's run colour", () => {
    const pulse = block(css, "@keyframes runPulse");

    expect(pulse).toContain("var(--run-ring)");
    expect(pulse).not.toContain("oklch(");
  });

  it("Given reduced motion When preferred Then every animation and transition is switched off", () => {
    const reduced = css.slice(css.indexOf("@media (prefers-reduced-motion: reduce)"));

    expect(reduced).toMatch(/animation:\s*none\s*!important/);
    expect(reduced).toMatch(/transition:\s*none\s*!important/);
  });

  it("Given reduced motion When preferred Then the station breathing class is switched off there", () => {
    const start = css.indexOf("@media (prefers-reduced-motion: reduce)");
    const reduced = css.slice(start, css.indexOf("\n}\n", start));

    expect(css).toContain(".station.breathe {");
    expect(reduced).toContain(".station.breathe");
  });

  it("Given the bldGlow keyframes When read Then the glow swells from scale 0.15 at opacity 0.35 to scale 1 at opacity 0", () => {
    // Given
    const keyframes = block(css, "@keyframes bldGlow");

    // When
    const [from = "", to = ""] = keyframes.split("100%");

    // Then
    expect(from).toContain("0% {");
    expect(from).toContain("transform: scale(0.15);");
    expect(from).toContain("opacity: 0.35;");
    expect(to).toContain("transform: scale(1);");
    expect(to).toContain("opacity: 0;");
  });

  it("Given the glow rule When read Then it runs bldGlow over 2.8s, easing out, forever", () => {
    // Given
    const rule = ".bld-glow";

    // When
    const glow = block(css, rule);

    // Then
    expect(glow).toContain("animation: bldGlow 2.8s ease-out infinite;");
  });

  it("Given reduced motion When preferred Then the station glow is switched off there", () => {
    // Given
    const start = css.indexOf("@media (prefers-reduced-motion: reduce)");

    // When
    const reduced = css.slice(start, css.indexOf("\n}\n", start));

    // Then
    expect(reduced).toMatch(/\.bld-glow[\s,{]/);
  });
});

describe("the New factory success card", () => {
  it("Given the head and name rules When read Then a long name is held to the card width and wraps inside it", () => {
    expect(block(css, ".nf-success-head")).toContain("max-width: 100%;");
    expect(block(css, ".nf-success-head .ficon")).toContain("flex-shrink: 0;");
    const name = block(css, ".nf-success-name");
    expect(name).toContain("min-width: 0;");
    expect(name).toContain("overflow-wrap: anywhere;");
  });
});

describe("the New factory name preview", () => {
  it("Given the preview rules When read Then the icon keeps its size and the text shrinks and wraps a long key", () => {
    // Given
    const icon = block(css, ".nf-preview .ficon");

    // When
    const text = block(css, ".nf-preview-text");

    // Then
    expect(icon).toContain("flex-shrink: 0;");
    expect(text).toContain("min-width: 0;");
    expect(text).toContain("overflow-wrap: anywhere;");
  });
});

describe("the building", () => {
  it("Given the face and hit rules When read Then the faces ignore the pointer and the transparent hit outline takes it with the grab hand", () => {
    // Given
    const faces = block(css, ".bld-side,\n.bld-top");

    // When
    const hit = block(css, ".bld-hit");

    // Then
    expect(faces).toContain("pointer-events: none;");
    expect(faces).not.toContain("cursor: pointer;");
    expect(hit).toContain("fill: transparent;");
    expect(hit).toContain("stroke: none;");
    expect(hit).toContain("pointer-events: all;");
    expect(hit).toContain("cursor: grab;");
  });

  it("Given the building's canvas, label and station card rules When read Then the canvas and label show the grab hand and the card keeps the default cursor", () => {
    // Given
    const canvas = block(css, ".building-canvas");

    // When
    const label = block(css, ".bld-label");

    // Then
    expect(canvas).toContain("cursor: grab;");
    expect(label).toContain("cursor: grab;");
    expect(block(css, ".bld-card")).toContain("cursor: default;");
  });

  it("Given the station target rules When read Then the transparent target takes the pointer and a pointed one is outlined in the bright text colour over the theme's station hit fill", () => {
    // Given
    const target = block(css, ".bld-station-hit");

    // When
    const pointed = block(css, ".bld-station-hit.on");

    // Then
    expect(target).toContain("fill: transparent;");
    expect(target).toContain("pointer-events: all;");
    expect(target).toContain("cursor: grab;");
    expect(pointed).toContain("fill: var(--bld-station-hit-fill);");
    expect(dark).toContain("--bld-station-hit-fill: oklch(1 0 0 / 0.1);");
    expect(pointed).toContain("stroke: var(--t1);");
  });

  it("Given the station card rules When read Then the card takes the pointer and a row's title is cut with an ellipsis on one line", () => {
    // Given
    const card = block(css, ".bld-card");

    // When
    const title = block(css, ".br-title");

    // Then
    expect(card).toContain("pointer-events: auto;");
    expect(title).toContain("white-space: nowrap;");
    expect(title).toContain("text-overflow: ellipsis;");
  });

  it("Given the stylesheet When the rules that reach a floor's .bld-g are read Then none applies a transform, so a highlighted floor stays in place", () => {
    // Given
    const rules = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map(([, selector = "", body = ""]) => ({ selector: selector.trim(), body }));

    // When
    const moving = rules.filter((rule) => /\.bld-g(?![\w-])/.test(rule.selector) && /(^|[\s;])transform\s*:/.test(rule.body));

    // Then
    expect(moving.map((rule) => rule.selector)).toEqual([]);
  });

  it("Given the glow rule When read Then it fills with the map's run blue at 40% opacity, half size about its own centre, and ignores the pointer", () => {
    // Given
    const rule = ".bld-glow";

    // When
    const glow = block(css, rule);

    // Then
    expect(glow).toContain("fill: var(--run-map);");
    expect(glow).toContain("opacity: 0.4;");
    expect(glow).toContain("transform: scale(0.5);");
    expect(glow).toContain("transform-box: fill-box;");
    expect(glow).toContain("transform-origin: center;");
    expect(glow).toContain("pointer-events: none;");
    expect(dark).toContain("--run-map: oklch(0.7 0.12 220);");
  });

  it("Given the highlighted floor rules When read Then the top, sides, blocks and label still change colour", () => {
    expect(block(css, ".bld-floor.lift .bld-top")).toContain("fill: var(--bld-lift-top);");
    expect(block(css, ".bld-floor.lift .bld-side.l")).toContain("fill: var(--bld-lift-side-l);");
    expect(block(css, ".bld-floor.lift .bld-side.r")).toContain("fill: var(--bld-lift-side-r);");
    expect(block(css, ".bld-floor.lift .bld-block")).toContain("fill: var(--bld-lift-block);");
    expect(block(css, ".bld-floor.lift .bld-label")).toContain("color: var(--t1);");
  });
});

describe("the overview canvas", () => {
  it("Given the canvas rule When read Then it clips its overflow so keyboard focus cannot scroll it", () => {
    const canvas = block(css, ".canvas");

    expect(canvas).toContain("overflow: clip;");
    expect(canvas).not.toContain("overflow: hidden;");
  });
});

describe("the narrow ticket page", () => {
  // Each 767.98px media block ends at the first closing brace that starts a line.
  const narrow = [...css.matchAll(/@media \(max-width: 767\.98px\) \{([\s\S]*?)\n\}/g)].map((m) => m[1]).join("\n");

  it("Given the 767.98px media query When read Then the banner text, banner buttons and link titles give way there", () => {
    expect(narrow).toMatch(/\.banner-text \{[^}]*min-width: min\(220px, 100%\);/);
    expect(narrow).toMatch(/\.banner-buttons \{[^}]*flex-wrap: wrap;[^}]*min-width: 0;/);
    expect(narrow).toMatch(/\.link-text \{[^}]*white-space: normal;/);
  });

  it("Given the rules outside any media query When read Then the banner keeps its 220px text and its buttons on one line", () => {
    expect(block(css, ".banner-text")).toContain("min-width: 220px;");
    expect(block(css, ".banner-buttons")).toContain("flex: none;");
    expect(block(css, ".banner-buttons")).toContain("white-space: nowrap;");
  });
});

describe("the factory overview held chips", () => {
  it("Given a held ticket's chip When its dot rule is read Then the dot is filled with a visible colour", () => {
    // Given
    const selector = ".chip i.held";

    // When
    const dot = block(css, selector);

    // Then
    expect(dot).toContain("background: var(--t3);");
  });

});

describe("the station side panel", () => {
  it("Given the side-panel dot has its own class When its base rule is read Then it sets no run fill", () => {
    // Given
    const source = css;

    // When
    const base = block(source, ".panel-dot");

    // Then
    expect(base).not.toContain("background");
  });

  it("Given a held ticket's panel dot When its rule is read Then it is filled grey like the held chip dot", () => {
    // Given
    const selector = ".panel-dot.held";

    // When
    const held = block(css, selector);

    // Then
    expect(held).toContain("background: var(--t3);");
  });

  it("Given an idle ticket's panel dot When the idle dot rule is read Then it is a hollow ring with no fill", () => {
    // Given
    const source = css;

    // When
    const idle = block(source, ".panel-dot.idle");

    // Then
    expect(idle).not.toContain("background");
    expect(idle).toContain("border: 1px solid var(--t3);");
  });
});
