import { readFileSync } from "node:fs";
import { inflateSync } from "node:zlib";
import { describe, expect, it } from "vitest";

const DARK_QUERY = /@media\s*\(\s*prefers-color-scheme:\s*dark\s*\)\s*\{((?:[^{}]*\{[^{}]*\})*[^{}]*)\}/;
const LIGHT_TAB = "#ffffff";
const DARK_TAB = "#202124";

function readIcon(): SVGSVGElement {
  const doc = new DOMParser().parseFromString(readFileSync("public/icon.svg", "utf8"), "image/svg+xml");
  const svg = doc.documentElement;
  if (!(svg instanceof SVGSVGElement)) throw new Error("public/icon.svg is not an SVG document");
  return svg;
}

function fillsBySelector(css: string): Map<string, string> {
  const rules = [...css.matchAll(/([^{}]+)\{[^{}]*\bfill:\s*([^;}\s]+)[^{}]*\}/g)];
  return new Map(rules.map((rule) => [(rule[1] ?? "").trim(), rule[2] ?? ""]));
}

function luminance(hex: string): number {
  const match = /^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(hex);
  if (!match) throw new Error(`${hex} is not a #rrggbb colour`);
  const [r, g, b] = match.slice(1).map((part) => {
    const channel = parseInt(part, 16) / 255;
    return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * (r ?? 0) + 0.7152 * (g ?? 0) + 0.0722 * (b ?? 0);
}

function contrast(a: string, b: string): number {
  const [light, dark] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return ((light ?? 0) + 0.05) / ((dark ?? 0) + 0.05);
}

function schemeFills(): { light: string[]; dark: string[] } {
  const css = readIcon().querySelector("style")?.textContent ?? "";
  const light = fillsBySelector(css.replace(DARK_QUERY, ""));
  const dark = new Map([...light, ...fillsBySelector(DARK_QUERY.exec(css)?.[1] ?? "")]);
  return { light: [...light.values()], dark: [...dark.values()] };
}

describe("public/icon.svg", () => {
  it("Given the icon When its viewBox is read Then it is square", () => {
    // Given
    const svg = readIcon();

    // When
    const [, , width, height] = (svg.getAttribute("viewBox") ?? "").trim().split(/[\s,]+/).map(Number);

    // Then
    expect(width).toBeGreaterThan(0);
    expect(width).toBe(height);
  });

  it("Given the icon When its style is read Then it has a prefers-color-scheme: dark rule with fills", () => {
    // Given
    const svg = readIcon();

    // When
    const css = svg.querySelector("style")?.textContent ?? "";

    // Then
    expect(fillsBySelector(DARK_QUERY.exec(css)?.[1] ?? "").size).toBeGreaterThan(0);
  });

  it.each([
    ["light", LIGHT_TAB],
    ["dark", DARK_TAB],
  ] as const)("Given the %s scheme's fills When set against a %s tab Then each reaches 3:1", (scheme, tab) => {
    // Given
    const colours = schemeFills()[scheme];

    // When
    const ratios = colours.map((colour) => [colour, contrast(colour, tab)] as const);

    // Then
    expect(ratios.length).toBeGreaterThan(0);
    for (const [colour, ratio] of ratios) {
      expect(ratio, `${colour} on ${tab}`).toBeGreaterThanOrEqual(3);
    }
  });
});

const PNG_SIGNATURE = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a];

function paeth(left: number, up: number, upLeft: number): number {
  const p = left + up - upLeft;
  const [dl, du, dul] = [Math.abs(p - left), Math.abs(p - up), Math.abs(p - upLeft)];
  return dl <= du && dl <= dul ? left : du <= dul ? up : upLeft;
}

// Decodes a non-interlaced 8-bit RGBA PNG, the format Chromium's screenshots are written in, to #rrggbb per opaque pixel.
function opaquePixels(png: Buffer): string[] {
  const width = png.readUInt32BE(16);
  if (png[24] !== 8 || png[25] !== 6 || png[28] !== 0) throw new Error("icon-32.png is not non-interlaced 8-bit RGBA");
  const idat: Buffer[] = [];
  for (let at = 8; at < png.length; at += 12 + png.readUInt32BE(at)) {
    if (png.toString("latin1", at + 4, at + 8) === "IDAT") idat.push(png.subarray(at + 8, at + 8 + png.readUInt32BE(at)));
  }
  const raw = inflateSync(Buffer.concat(idat));
  const stride = width * 4;
  const rows: Uint8Array[] = [];
  for (let at = 0; at < raw.length; at += stride + 1) {
    const filter = raw[at];
    const line = Uint8Array.from(raw.subarray(at + 1, at + 1 + stride));
    const above = rows.at(-1) ?? new Uint8Array(stride);
    for (let i = 0; i < stride; i++) {
      const [left, up, upLeft] = [i >= 4 ? (line[i - 4] ?? 0) : 0, above[i] ?? 0, i >= 4 ? (above[i - 4] ?? 0) : 0];
      const predictor = [0, left, up, (left + up) >> 1, paeth(left, up, upLeft)][filter ?? 0] ?? 0;
      line[i] = ((line[i] ?? 0) + predictor) & 0xff;
    }
    rows.push(line);
  }
  return rows.flatMap((row) =>
    Array.from({ length: width }, (_, x) => row.subarray(x * 4, x * 4 + 4))
      .filter((pixel) => pixel[3] === 255)
      .map((pixel) => `#${[...pixel.subarray(0, 3)].map((c) => c.toString(16).padStart(2, "0")).join("")}`),
  );
}

describe("public/icon-32.png", () => {
  it("Given the PNG icon When its header is read Then it is a 32x32 PNG", () => {
    // Given
    const png = readFileSync("public/icon-32.png");

    // When
    const signature = [...png.subarray(0, 8)];
    const chunk = png.toString("latin1", 12, 16);
    const [width, height] = [png.readUInt32BE(16), png.readUInt32BE(20)];

    // Then
    expect(signature).toEqual(PNG_SIGNATURE);
    expect(chunk).toBe("IHDR");
    expect([width, height]).toEqual([32, 32]);
  });

  it.each([LIGHT_TAB, DARK_TAB])("Given the PNG icon When its opaque pixels are set against a %s tab Then each reaches 3:1", (tab) => {
    // Given
    const pixels = new Set(opaquePixels(readFileSync("public/icon-32.png")));

    // When
    const ratios = [...pixels].map((colour) => [colour, contrast(colour, tab)] as const);

    // Then
    expect(ratios.length).toBeGreaterThan(0);
    for (const [colour, ratio] of ratios) {
      expect(ratio, `${colour} on ${tab}`).toBeGreaterThanOrEqual(3);
    }
  });
});

describe.each(["index.html", "fixtures.html"])("%s", (page) => {
  it("Given the page When its icon links are read Then one links /icon.svg as image/svg+xml", () => {
    // Given
    const doc = new DOMParser().parseFromString(readFileSync(page, "utf8"), "text/html");

    // When
    const icons = [...doc.querySelectorAll('link[rel="icon"]')].map((link) => [link.getAttribute("href"), link.getAttribute("type")]);

    // Then
    expect(icons).toContainEqual(["/icon.svg", "image/svg+xml"]);
  });

  it("Given the page When its icon links are read Then one links /icon-32.png as a 32x32 image/png", () => {
    // Given
    const doc = new DOMParser().parseFromString(readFileSync(page, "utf8"), "text/html");

    // When
    const icons = [...doc.querySelectorAll('link[rel="icon"]')].map((link) => [
      link.getAttribute("href"),
      link.getAttribute("type"),
      link.getAttribute("sizes"),
    ]);

    // Then
    expect(icons).toContainEqual(["/icon-32.png", "image/png", "32x32"]);
  });
});
