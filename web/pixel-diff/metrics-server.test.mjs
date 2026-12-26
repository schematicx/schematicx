import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { DatabaseSync } from "node:sqlite";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { watchPageErrors } from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, "..", "..");

async function browserUnavailable() {
  if (!existsSync(path.join(here, "node_modules"))) return "web/pixel-diff/node_modules is missing";
  const { chromium } = await import("playwright-core");
  return existsSync(chromium.executablePath()) ? undefined : "no Chromium is installed for playwright-core";
}

const reason = await browserUnavailable();
if (reason) console.error(`\n!!! The Metrics page tests against the Go server did NOT run: ${reason}. !!!\n`);

const temps = [];
function tempDir() {
  const dir = mkdtempSync(path.join(tmpdir(), "schematicx-metrics-"));
  temps.push(dir);
  return dir;
}

function git(dir, args, env = {}) {
  execFileSync("git", ["-C", dir, "-c", "user.name=test", "-c", "user.email=test", ...args], {
    env: { ...process.env, ...env },
    stdio: "pipe",
  });
}

// A clone of acme/widgets whose bare origin has main; with squashedAt, origin's main also has the squash commit
// "Add x (#7)" adding 25 lines, committed then, which the clone has not fetched.
function gitClone({ squashedAt } = {}) {
  const clone = tempDir();
  const origin = tempDir();
  execFileSync("git", ["-C", origin, "init", "--quiet", "--bare", "--initial-branch=main"]);
  execFileSync("git", ["-C", clone, "init", "--quiet", "--initial-branch=main"]);
  git(clone, ["commit", "--quiet", "--allow-empty", "-m", "init"]);
  git(clone, ["remote", "add", "origin", origin]);
  git(clone, ["push", "--quiet", "origin", "main"]);
  git(clone, ["remote", "set-head", "origin", "main"]);
  if (squashedAt) {
    const lines = Array.from({ length: 25 }, (_, i) => `line ${i + 1}`).join("\n");
    writeFileSync(path.join(clone, "x.txt"), `${lines}\n`);
    git(clone, ["add", "x.txt"]);
    const date = squashedAt.toISOString();
    git(clone, ["commit", "--quiet", "-m", "Add x (#7)"], { GIT_AUTHOR_DATE: date, GIT_COMMITTER_DATE: date });
    git(clone, ["push", "--quiet", "origin", "main"]);
    git(clone, ["reset", "--quiet", "--hard", "HEAD^"]);
  }
  return clone;
}

// An initialised home serving clone as acme/widgets on a free port, whose M-1 ended done with PR #7 after one run at
// answer that spent 8000 input and 200 output tokens, 9000 weighted. Returns the home and its access token.
function homeWithMergedWorkItem(binary, clone) {
  const home = tempDir();
  const out = execFileSync(binary, ["init", "--home", home, "--repo", clone, "--github", "acme/widgets", "--yes"], {
    encoding: "utf8",
  });
  const token = out.match(/^access token:\n(\S+)$/m)?.[1];
  assert.ok(token, `init printed no access token: ${out}`);
  const configPath = path.join(home, "config.yaml");
  writeFileSync(configPath, readFileSync(configPath, "utf8").replace(/^listen: .*$/m, "listen: 127.0.0.1:0"));
  const db = new DatabaseSync(path.join(home, "schematicx.db"));
  try {
    const now = new Date().toISOString().replace(/\.\d+Z$/, "Z");
    const ticket = db
      .prepare(
        `INSERT INTO tickets (tracker, key, tracker_id, url, title, text, author, created_at, state)
         VALUES ('github', 'acme/widgets#3', '', 'https://github.com/acme/widgets/issues/3', 'Add x', '', 'octo', ?,
           'done')`,
      )
      .run(now);
    const { lastInsertRowid } = db
      .prepare(
        `INSERT INTO work_items (factory, letter, number, repo, ticket_id, title, body, station, created_at, ended,
           pr_number)
         VALUES ('minimal', 'M', 1, 'acme/widgets', ?, 'Add x', '', 'answer', ?, 1, 7)`,
      )
      .run(ticket.lastInsertRowid, now);
    db.prepare("INSERT INTO letter_counters (letter, last_number) VALUES ('M', 1)").run();
    db.prepare(
      `INSERT INTO runs (work_item_id, status, started_at, ended_at, station, input_tokens, output_tokens)
       VALUES (?, 'done', ?, ?, 'answer', 8000, 200)`,
    ).run(lastInsertRowid, now, now);
  } finally {
    db.close();
  }
  return { home, token };
}

// Starts `schematicx start` on home and resolves with its address once it prints it.
function startServer(binary, home) {
  const server = spawn(binary, ["start", "--home", home], {
    env: { ...process.env, GITHUB_TOKEN: "not-a-real-token" },
    stdio: ["ignore", "pipe", "pipe"],
  });
  let stderr = "";
  server.stderr.on("data", (chunk) => (stderr += chunk));
  const address = new Promise((resolve, reject) => {
    let stdout = "";
    server.stdout.on("data", (chunk) => {
      stdout += chunk;
      const line = stdout.match(/^(http:\/\/\S+)\n/);
      if (line) resolve(line[1]);
    });
    server.on("exit", (code) => reject(new Error(`schematicx start exited ${code} before serving: ${stderr}`)));
  });
  const stop = async () => {
    if (server.exitCode !== null) return;
    const exited = new Promise((resolve) => server.on("exit", resolve));
    server.kill("SIGTERM");
    await exited;
  };
  return { address, stop, stderr: () => stderr };
}

// Polls GET /api/usage under the page's session until it lists a PR, so the start sweep has measured it.
async function waitForMeasuredPR(page, base, stderr) {
  const deadline = Date.now() + 15_000;
  for (;;) {
    const response = await page.request.get(`${base}api/usage`);
    const body = await response.json();
    if (body.pullRequests?.length > 0) return;
    if (Date.now() > deadline) throw new Error(`the start sweep measured no PR; /api/usage = ${JSON.stringify(body)}; stderr: ${stderr()}`);
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
}

async function signIn(page, base, token) {
  const watcher = watchPageErrors(page);
  await page.goto(base);
  await page.getByTestId("token-input").fill(token);
  await page.getByTestId("token-continue").click();
  await watcher.waitFor(page.getByTestId("token-card"), { state: "detached", timeout: 10_000 });
  return watcher;
}

describe("the Metrics page served by the Go server", { skip: reason ? `Metrics server tests did NOT run: ${reason}` : false }, () => {
  let browser;
  let binary;
  const servers = [];

  before(async () => {
    binary = path.join(tempDir(), "schematicx");
    execFileSync("go", ["build", "-o", binary, "./cmd/schematicx"], { cwd: repoRoot, stdio: "pipe" });
    const { chromium } = await import("playwright-core");
    browser = await chromium.launch();
  });

  after(async () => {
    await Promise.all(servers.map((stop) => stop()));
    await browser?.close();
    for (const dir of temps) rmSync(dir, { recursive: true, force: true });
  });

  test("Given M-1 ended with PR #7, whose squash commit an hour ago origin has, When opening #metrics and hovering #7's dot Then it is the only dot and its card gives M-1, Add x, 36k per 100 lines and 25 lines", async () => {
    // Given
    const clone = gitClone({ squashedAt: new Date(Date.now() - 3_600_000) });
    const { home, token } = homeWithMergedWorkItem(binary, clone);
    const server = startServer(binary, home);
    servers.push(server.stop);
    const base = await server.address;
    const context = await browser.newContext();
    const page = await context.newPage();
    const watcher = await signIn(page, base, token);
    await waitForMeasuredPR(page, base, server.stderr);

    // When
    await page.goto(`${base}#metrics`);
    await watcher.waitFor(page.getByTestId("metrics-pr-7"), { timeout: 10_000 });
    await page.getByTestId("metrics-pr-7").hover();
    await watcher.waitFor(page.getByTestId("metrics-card"), { timeout: 5_000 });

    // Then
    assert.equal(await page.locator("[data-testid^=metrics-pr-]").count(), 1);
    const card = page.getByTestId("metrics-card");
    assert.equal(await card.locator(".us-card-ref").textContent(), "M-1");
    assert.equal(await card.locator(".us-card-title").textContent(), "Add x");
    assert.equal(await card.locator(".us-card-v").textContent(), "36k per 100 lines");
    assert.match(await card.locator(".us-card-meta").textContent(), /^25 lines · merged /);
    await context.close();
  });

  test("Given M-1 ended with PR #7, whose squash commit origin does not have, When opening #metrics Then it shows the empty state", async () => {
    // Given
    const clone = gitClone();
    const { home, token } = homeWithMergedWorkItem(binary, clone);
    const server = startServer(binary, home);
    servers.push(server.stop);
    const base = await server.address;
    const context = await browser.newContext();
    const page = await context.newPage();
    const watcher = await signIn(page, base, token);

    // When
    await page.goto(`${base}#metrics`);

    // Then
    await watcher.waitFor(page.getByTestId("metrics-empty"), { timeout: 10_000 });
    assert.equal(await page.locator("[data-testid^=metrics-pr-]").count(), 0);
    await context.close();
  });
});
