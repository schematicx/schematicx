import { defineConfig, devices } from "@playwright/test";

// The rules in README.md: a slow suite is answered by removing or simplifying a test, never by raising globalTimeout.
export default defineConfig({
  testDir: ".",
  testMatch: "*.spec.mjs",
  globalSetup: "./engine.mjs",
  globalTimeout: 60_000,
  retries: 0,
  forbidOnly: true,
  outputDir: "test-results",
  reporter: process.env.CI ? [["list"], ["html", { outputFolder: "playwright-report", open: "never" }]] : "list",
  use: { trace: "retain-on-failure", screenshot: "off", video: "off" },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
