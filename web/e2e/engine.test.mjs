import assert from "node:assert/strict";
import { chmodSync, existsSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { test } from "node:test";
import { start } from "./engine.mjs";

function running(pid) {
  try {
    process.kill(pid, 0);
    return true;
  } catch (error) {
    if (error.code === "ESRCH") return false;
    throw error;
  }
}

test("start: Given a binary that prints no address and ignores SIGTERM, When the address limit passes, Then start fails and the process is gone", { timeout: 10_000 }, async (t) => {
  // Given a binary that prints only to stderr, never its address, and ignores SIGTERM
  const dir = mkdtempSync(path.join(tmpdir(), "schematicx-e2e-engine-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const binary = path.join(dir, "silent");
  const body = `process.on("SIGTERM", () => {}); process.stderr.write("still warming up\\n"); setInterval(() => {}, 1000);`;
  writeFileSync(binary, `#!${process.execPath}\n${body}\n`);
  chmodSync(binary, 0o755);
  const begun = Date.now();

  // When starting it with a 1-second address limit and a 500 ms grace after SIGTERM
  const server = start(binary, dir, process.env, { addressTimeout: 1_000, killAfter: 500 });
  t.after(() => running(server.pid) && process.kill(server.pid, "SIGKILL"));
  const failure = await server.address.then(
    () => assert.fail("start resolved an address"),
    (error) => error,
  );

  // Then start fails well before the suite's limit, naming the missing address and the stderr so far, and the process is gone
  assert.match(failure.message, /printed no address within 1 s/);
  assert.match(failure.message, /still warming up/);
  assert.ok(Date.now() - begun < 10_000, `start took ${Date.now() - begun} ms to fail`);
  assert.equal(running(server.pid), false, `process ${server.pid} is still running`);
});

test("start: Given a binary that prints its address only when asked to stop, When the address limit passes, Then start fails and the process is gone", { timeout: 10_000 }, async (t) => {
  // Given a binary that prints no address until SIGTERM, then prints one, leaves a marker and lingers before it exits
  const dir = mkdtempSync(path.join(tmpdir(), "schematicx-e2e-engine-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const binary = path.join(dir, "late");
  const printed = path.join(dir, "printed");
  const body = `const fs = require("node:fs");
const path = require("node:path");
process.on("SIGTERM", () => {
  process.stdout.write("http://127.0.0.1:1\\n", () => fs.writeFileSync(path.join(__dirname, "printed"), ""));
  setTimeout(() => process.exit(0), 200);
});
process.stderr.write("ready\\n");
setInterval(() => {}, 1000);`;
  writeFileSync(binary, `#!${process.execPath}\n${body}\n`);
  chmodSync(binary, 0o755);

  // When its address is due as soon as it is ready for SIGTERM
  const ready = (child) => new Promise((resolve) => child.stderr.on("data", (chunk) => String(chunk).includes("ready") && resolve()));
  const server = start(binary, dir, process.env, { addressTimeout: 2_000, killAfter: 2_000, addressDeadline: ready });
  t.after(() => running(server.pid) && process.kill(server.pid, "SIGKILL"));
  const failure = await server.address.then(
    (address) => assert.fail(`start resolved ${address}`),
    (error) => error,
  );

  // Then the binary printed its address when asked to stop, yet start fails naming the missing address, and the process is gone
  assert.ok(existsSync(printed), "the binary never printed its address after SIGTERM");
  assert.match(failure.message, /printed no address within 2 s/);
  assert.equal(running(server.pid), false, `process ${server.pid} is still running`);
});
