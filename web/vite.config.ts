import { fileURLToPath } from "node:url";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vitest/config";

const page = (name: string) => fileURLToPath(new URL(name, import.meta.url));

export default defineConfig(({ command }) => ({
  plugins: [react()],
  // The demo page's list of states is left out of the build the binary embeds; vite.demo.config.ts keeps it.
  define: { __DEMO_INDEX__: JSON.stringify(command === "serve") },
  build: { assetsInlineLimit: 0, rolldownOptions: { input: { index: page("./index.html"), fixtures: page("./fixtures.html") } } },
  // Every bare import under src/, so the crawl after start finds nothing new and parallel servers never re-bundle.
  optimizeDeps: {
    entries: ["index.html", "fixtures.html"],
    include: ["react", "react-dom", "react-dom/client", "react/jsx-runtime", "react/jsx-dev-runtime"],
  },
  test: {
    environment: "jsdom",
    setupFiles: ["src/test-setup.ts"],
    include: ["src/**/*.test.{ts,tsx}"],
    coverage: {
      provider: "v8",
      include: ["src/**"],
      exclude: ["src/**/*.test.{ts,tsx}", "src/test-setup.ts", "src/fixtures/**"],
      reporter: ["json-summary", "lcov", "text-summary"],
      reportsDirectory: "coverage",
      // autoUpdate rewrites these numbers when coverage rises, floored so a rerun never fails on a fraction.
      thresholds: {
        autoUpdate: (newThreshold) => Math.floor(newThreshold),
        statements: 97,
        branches: 94,
        functions: 97,
        lines: 98,
      },
    },
  },
}));
