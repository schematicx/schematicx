// Renders web/public/icon.svg to the 32x32 web/public/icon-32.png for browsers that show no SVG icon.
// Run from web/pixel-diff: `node render-icon.mjs`. Needs the Chromium that playwright-core launches.
import { readFile, writeFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright-core";

const SIZE = 32;
const svgPath = fileURLToPath(new URL("../public/icon.svg", import.meta.url));
const pngPath = fileURLToPath(new URL("../public/icon-32.png", import.meta.url));

// A PNG can't follow prefers-color-scheme, so the base is a grey that reaches 3:1 on both a white and a #202124 tab.
const BOTH_TABS = ".base { fill: #767676; } .accent { fill: #00876d; }";

const svg = (await readFile(svgPath, "utf8")).replace("</style>", `${BOTH_TABS}\n  </style>`);
const browser = await chromium.launch();
try {
  const page = await browser.newPage({ viewport: { width: SIZE, height: SIZE }, colorScheme: "light" });
  await page.setContent(
    `<style>html,body{margin:0;background:transparent}svg{display:block;width:${SIZE}px;height:${SIZE}px}</style>${svg}`,
  );
  await writeFile(pngPath, await page.screenshot({ omitBackground: true }));
} finally {
  await browser.close();
}
