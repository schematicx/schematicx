import { execFileSync, spawn } from "node:child_process";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { seedDatabase, seedRepo, seeded } from "./seed.mjs";

// No request may leave the machine: a closed local port as the proxy makes every GitHub call fail at once.
const offline = {
  GITHUB_TOKEN: "not-a-real-token",
  HTTPS_PROXY: "http://127.0.0.1:9",
  HTTP_PROXY: "http://127.0.0.1:9",
  https_proxy: "http://127.0.0.1:9",
  http_proxy: "http://127.0.0.1:9",
  NO_PROXY: "127.0.0.1,localhost",
  no_proxy: "127.0.0.1,localhost",
};

function fakeClaude(dir) {
  const bin = path.join(dir, "bin");
  mkdirSync(bin);
  const marker = path.join(dir, "claude-was-started");
  const script = path.join(bin, "claude");
  writeFileSync(script, `#!/bin/sh\ntouch '${marker}'\nexit 1\n`);
  chmodSync(script, 0o755);
  return { bin, marker };
}

function init(binary, home, clone, env) {
  const out = execFileSync(binary, ["init", "--home", home, "--repo", clone, "--github", seeded.repo, "--yes"], {
    encoding: "utf8",
    env,
  });
  const token = out.match(/^access token:\n(\S+)$/m)?.[1];
  if (!token) throw new Error(`schematicx init printed no access token: ${out}`);
  const configPath = path.join(home, "config.yaml");
  writeFileSync(configPath, readFileSync(configPath, "utf8").replace(/^listen: .*$/m, "listen: 127.0.0.1:0"));
  return token;
}

// An engine that prints no address holds the suite until its 60 s limit; 15 s is well past a normal start.
const addressLimit = 15_000;
const sigtermGrace = 3_000;

// addressDeadline, when given, decides when the address is late instead of the timer, so a test can wait for its fixture.
export function start(binary, home, env, { addressTimeout = addressLimit, killAfter = sigtermGrace, addressDeadline } = {}) {
  const server = spawn(binary, ["start", "--home", home], { env, stdio: ["ignore", "pipe", "pipe"] });
  let stderr = "";
  server.stderr.on("data", (chunk) => (stderr += chunk));
  const exited = new Promise((resolve) => server.on("exit", resolve));
  const stop = async () => {
    if (server.exitCode !== null || server.signalCode !== null) return;
    server.kill("SIGTERM");
    let timer;
    const late = new Promise((resolve) => (timer = setTimeout(resolve, killAfter, "late")));
    const outcome = await Promise.race([exited, late]);
    clearTimeout(timer);
    if (outcome !== "late") return;
    server.kill("SIGKILL");
    await exited;
  };
  const address = new Promise((resolve, reject) => {
    let settled = false;
    let timer;
    const due = addressDeadline ? addressDeadline(server) : new Promise((late) => (timer = setTimeout(late, addressTimeout)));
    due.then(async () => {
      if (settled) return;
      settled = true;
      const seen = stderr;
      await stop();
      const limit = addressDeadline ? "by its deadline" : `within ${addressTimeout / 1000} s`;
      reject(new Error(`schematicx start printed no address ${limit}: ${seen}`));
    });
    let stdout = "";
    server.stdout.on("data", (chunk) => {
      stdout += chunk;
      const line = stdout.match(/^(http:\/\/\S+)\n/);
      if (line && !settled) {
        settled = true;
        clearTimeout(timer);
        resolve(line[1]);
      }
    });
    server.on("exit", (code) => {
      clearTimeout(timer);
      if (settled) return;
      settled = true;
      reject(new Error(`schematicx start exited ${code} before serving: ${stderr}`));
    });
  });
  return { address, stop, pid: server.pid };
}

// Starts one seeded engine for the whole suite and hands its address and token to the tests through the environment,
// which the workers inherit. The returned teardown fails the run when anything started an agent.
export default async function globalSetup() {
  const binary = process.env.SCHEMATICX_E2E_BINARY;
  if (!binary || !existsSync(binary)) throw new Error("SCHEMATICX_E2E_BINARY names no binary; run the suite with node run.mjs");
  const dir = mkdtempSync(path.join(tmpdir(), "schematicx-e2e-"));
  // The gateway reaches each repo at <github>/<owner>/<repo>.git, so the origin stands in for GitHub's.
  const [home, clone, github] = ["home", "clone", "github"].map((name) => path.join(dir, name));
  const origin = path.join(github, `${seeded.repo}.git`);
  mkdirSync(clone);
  mkdirSync(origin, { recursive: true });
  let server;
  try {
    const claude = fakeClaude(dir);
    seedRepo(clone, origin);
    const env = {
      ...process.env,
      ...offline,
      PATH: `${claude.bin}${path.delimiter}${process.env.PATH}`,
      SCHEMATICX_GITHUB_GIT_ROOT: github,
    };
    const token = init(binary, home, clone, env);
    // init checks claude with `claude -p ok` by design; only a start from the engine itself counts.
    rmSync(claude.marker, { force: true });
    seedDatabase(path.join(home, "schematicx.db"));
    server = start(binary, home, env);
    process.env.E2E_BASE_URL = await server.address;
    process.env.E2E_TOKEN = token;
    return async () => {
      await server.stop();
      const agentStarted = existsSync(claude.marker);
      rmSync(dir, { recursive: true, force: true });
      if (agentStarted) throw new Error("The engine started claude during the suite; seed only work items the engine never picks up.");
    };
  } catch (error) {
    await server?.stop();
    rmSync(dir, { recursive: true, force: true });
    throw error;
  }
}
