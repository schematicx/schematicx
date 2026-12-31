// Builds the demo page (fixtures.html) into dist-demo/: one self-contained file, with its JS, CSS and fonts inlined, so
// it opens from disk without a server or a network. web/dist, which the binary embeds, is left alone.
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import react from "@vitejs/plugin-react";
import { defineConfig, type Plugin } from "vite";
import { viteSingleFile } from "vite-plugin-singlefile";

const file = (name: string) => fileURLToPath(new URL(name, import.meta.url));

const THEME_INIT_TAG = '<script src="/theme-init.js"></script>';
const ICON_LINK = /^[ \t]*<link rel="icon"[^>]*>\r?\n/gm;

// With publicDir off neither theme-init.js nor the icons are copied, so the script is inlined and the icons dropped.
const inlinePublicFiles: Plugin = {
  name: "inline-public-files",
  transformIndexHtml: {
    order: "pre",
    handler(html) {
      if (!html.includes(THEME_INIT_TAG)) throw new Error(`fixtures.html no longer has ${THEME_INIT_TAG}`);
      const themeInit = readFileSync(file("./public/theme-init.js"), "utf8");
      return html.replace(THEME_INIT_TAG, () => `<script>\n${themeInit}</script>`).replace(ICON_LINK, "");
    },
  },
};

export default defineConfig({
  plugins: [inlinePublicFiles, react(), viteSingleFile()],
  define: { __DEMO_INDEX__: "true" },
  publicDir: false,
  build: {
    outDir: "dist-demo",
    emptyOutDir: true,
    sourcemap: false,
    // Every font must become a data URL.
    assetsInlineLimit: Number.MAX_SAFE_INTEGER,
    rolldownOptions: { input: file("./fixtures.html") },
  },
});
