// Builds the old client's fixtures.html into one self-contained file that opens from disk with no network requests.
// build-old-client.mjs copies it into the exported old web/ and runs vite there, so imports resolve against that tree.
import { readFileSync } from "node:fs";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";
import { viteSingleFile } from "vite-plugin-singlefile";

const themeInitTag = '<script src="/theme-init.js"></script>';

// The old page loads its theme script from public/, which a file from disk cannot fetch; inline it instead.
const inlineThemeInit = {
  name: "inline-theme-init",
  transformIndexHtml: {
    order: "pre",
    handler(html) {
      if (!html.includes(themeInitTag)) throw new Error(`fixtures.html no longer holds ${themeInitTag}`);
      const script = readFileSync(new URL("./public/theme-init.js", import.meta.url), "utf8");
      return html.replace(themeInitTag, () => `<script>\n${script}</script>`);
    },
  },
};

export default defineConfig({
  plugins: [react(), inlineThemeInit, viteSingleFile()],
  publicDir: false,
  build: {
    outDir: process.env.OLD_CLIENT_OUT_DIR,
    emptyOutDir: true,
    sourcemap: false,
    // The old config sets 0; every font must become a data URL.
    assetsInlineLimit: Number.MAX_SAFE_INTEGER,
    rollupOptions: { input: "fixtures.html" },
  },
});
