import { readFileSync } from "node:fs";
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

function fills(css: string): string[] {
  return [...css.matchAll(/\bfill:\s*([^;}\s]+)/g)].map((match) => match[1] ?? "");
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
  const dark = DARK_QUERY.exec(css);
  return { light: fills(css.replace(DARK_QUERY, "")), dark: fills(dark?.[1] ?? "") };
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
    expect(css).toMatch(DARK_QUERY);
    expect(schemeFills().dark.length).toBeGreaterThan(0);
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
