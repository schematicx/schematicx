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

function fixturesUrl(port) {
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
