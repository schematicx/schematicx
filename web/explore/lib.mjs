import { spawn } from "node:child_process";
import { once } from "node:events";
import { createServer } from "node:net";
import path from "node:path";
import { fileURLToPath } from "node:url";

const webDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

export function freePort() {
  return new Promise((resolve, reject) => {
    const server = createServer();
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const { port } = server.address();
      server.close((error) => (error ? reject(error) : resolve(port)));
    });
  });
}

export function fixturesUrl(port) {
  return `http://127.0.0.1:${port}/fixtures.html`;
}

async function waitForServer(url) {
  for (let i = 0; i < 100; i++) {
    try {
      if ((await fetch(url)).ok) return;
    } catch {}
    await new Promise((r) => setTimeout(r, 200));
  }
  throw new Error(`no server at ${url}`);
}

/**
 * Starts the web dev server on the port, or a free one, and resolves once fixtures.html answers.
 * Rejects when a given port is already taken, when vite exits first, or when it does not answer within 20 seconds. `stop` kills vite and waits for it to exit.
 */
// Resolves when nothing listens on the port, so a server already there can't answer for the one about to start.
function portFree(port) {
  return new Promise((resolve, reject) => {
    const server = createServer();
    server.once("error", () => reject(new Error(`port ${port} is already in use`)));
    server.listen(port, "127.0.0.1", () => server.close(() => resolve()));
  });
}

export async function startFixturesServer(port) {
  if (port !== undefined) await portFree(port);
  const chosen = port ?? (await freePort());
  const url = fixturesUrl(chosen);
  // --bypass-lock: test files run in parallel, each with its own server on its own port, which Vite's lock refuses.
  const args = ["--host", "127.0.0.1", "--port", String(chosen), "--strictPort", "--bypass-lock"];
  const vite = spawn(path.join(webDir, "node_modules", ".bin", "vite"), args, {
    cwd: webDir,
    stdio: ["ignore", "ignore", "inherit"],
  });
  const stop = async () => {
    if (vite.exitCode !== null || vite.signalCode !== null) return;
    const exit = once(vite, "exit");
    vite.kill();
    await exit;
  };
  const exited = new Promise((_, reject) => vite.once("exit", (code) => reject(new Error(`vite exited with ${code}`))));
  exited.catch(() => undefined);
  try {
    await Promise.race([waitForServer(url), exited]);
  } catch (error) {
    await stop();
    throw error;
  }
  return { url, stop };
}

const STEP_FIELDS = {
  goto: { url: "optional string" },
  click: { selector: "string" },
  press: { key: "string" },
  type: { selector: "string", text: "string" },
  resize: { width: "number", height: "number" },
  reload: {},
  wait: { ms: "number" },
  screenshot: { name: "string" },
  eval: { script: "string" },
};

export class StepsError extends Error {}

export function parseSteps(json) {
  let data;
  try {
    data = typeof json === "string" ? JSON.parse(json) : json;
  } catch {
    throw new StepsError("The steps file is not valid JSON.");
  }
  if (typeof data !== "object" || data === null || Array.isArray(data)) throw new StepsError('The steps file must be an object like {"url": ..., "steps": [...]}.');
  let origin;
  try {
    origin = new URL(data.url).origin;
  } catch {
    throw new StepsError("The steps file needs a url that is a full web address.");
  }
  if (!Array.isArray(data.steps)) throw new StepsError("The steps file needs a steps list.");
  data.steps.forEach((step, i) => {
    const at = `Step ${i + 1}`;
    const fields = typeof step === "object" && step !== null ? STEP_FIELDS[step.kind] : undefined;
    if (!fields) throw new StepsError(`${at} has an unknown kind, so use one of ${Object.keys(STEP_FIELDS).join(", ")}.`);
    for (const [field, type] of Object.entries(fields)) {
      const value = step[field];
      if (type === "optional string" && value === undefined) continue;
      const expected = type === "number" ? "number" : "string";
      if (typeof value !== expected || (expected === "number" && !Number.isFinite(value))) throw new StepsError(`${at} (${step.kind}) needs ${field} as a ${expected}.`);
    }
    if (step.kind === "goto" && step.url !== undefined) {
      let target;
      try {
        target = new URL(step.url).origin;
      } catch {
        throw new StepsError(`${at} (goto) has a url that is not a full web address.`);
      }
      if (target !== origin) throw new StepsError(`${at} (goto) must stay on ${origin}.`);
    }
  });
  return { url: data.url, steps: data.steps };
}

export function recordExitCode(outcome) {
  if (outcome === "done") return 0;
  if (outcome === "step-failed") return 1;
  return 2;
}
