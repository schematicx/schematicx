// Builds the binary outside the suite's 60 s globalTimeout, then runs `playwright test` against it.
import { execFileSync, spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, "..", "..");

async function browserUnavailable() {
  if (!existsSync(path.join(here, "node_modules"))) return "web/e2e/node_modules is missing";
  const { chromium } = await import("@playwright/test");
  return existsSync(chromium.executablePath()) ? undefined : "no Chromium is installed for @playwright/test";
}

async function run(args) {
  const reason = await browserUnavailable();
  if (reason) {
    console.error(`\n!!! The e2e suite against the real engine did NOT run: ${reason}. !!!\n`);
    if (process.env.PIXEL_DIFF_ALLOW_SKIP !== "1") return 1;
    console.error("The skip was allowed by PIXEL_DIFF_ALLOW_SKIP=1.");
    return 0;
  }
  const dir = mkdtempSync(path.join(tmpdir(), "schematicx-e2e-bin-"));
  try {
    const binary = path.join(dir, "schematicx");
    execFileSync("go", ["build", "-o", binary, "./cmd/schematicx"], { cwd: repoRoot, stdio: "inherit" });
    const result = spawnSync(path.join(here, "node_modules", ".bin", "playwright"), ["test", ...args], {
      cwd: here,
      env: { ...process.env, SCHEMATICX_E2E_BINARY: binary },
      stdio: "inherit",
    });
    if (result.error) throw result.error;
    return result.status ?? 1;
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

process.exitCode = await run(process.argv.slice(2));
