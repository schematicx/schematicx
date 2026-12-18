// Rebuilds design/refs/old-client.html, the old client's fixtures page as one self-contained file, from refs/old/clean.
// Rebuild with, from the repo root:
//   node design/tools/build-old-client.mjs
// It exports `web/` of refs/old/clean into a temp dir, runs `npm ci` there, adds vite-plugin-singlefile at the
// version design/package.json pins, and builds with old-client.vite.config.mjs. CI never runs it; it uses the file.
import { execFileSync } from "node:child_process";
import { copyFileSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = execFileSync("git", ["rev-parse", "--show-toplevel"], { cwd: here, encoding: "utf8" }).trim();
const target = path.join(repoRoot, "design", "refs", "old-client.html");
const singlefile = JSON.parse(readFileSync(path.join(repoRoot, "design", "package.json"), "utf8")).devDependencies[
  "vite-plugin-singlefile"
];

const temp = mkdtempSync(path.join(tmpdir(), "old-client-"));
try {
  const web = path.join(temp, "web");
  const out = path.join(temp, "out");
  const archive = execFileSync("git", ["archive", "refs/old/clean", "web"], { cwd: repoRoot, maxBuffer: 1 << 30 });
  execFileSync("tar", ["-x", "-C", temp], { input: archive });

  const npm = (args) => execFileSync("npm", args, { cwd: web, stdio: "inherit" });
  npm(["ci", "--no-audit", "--no-fund"]);
  npm(["install", "--no-save", "--no-audit", "--no-fund", `vite-plugin-singlefile@${singlefile}`]);

  copyFileSync(path.join(here, "old-client.vite.config.mjs"), path.join(web, "old-client.vite.config.mjs"));
  execFileSync("npx", ["vite", "build", "--config", "old-client.vite.config.mjs"], {
    cwd: web,
    stdio: "inherit",
    env: { ...process.env, OLD_CLIENT_OUT_DIR: out },
  });

  const html = readFileSync(path.join(out, "fixtures.html"), "utf8");
  // The build may name its own temp dir (e.g. in an error message); that path is a machine detail.
  const neutral = html.replaceAll(temp, "<old-client>");
  writeFileSync(target, neutral);
  console.log(`wrote ${path.relative(repoRoot, target)} (${neutral.length} bytes)`);
} finally {
  rmSync(temp, { recursive: true, force: true });
}
