import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { after, before, describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { browserUnavailable } from "./lib.mjs";

const run = promisify(execFile);
const here = path.dirname(fileURLToPath(import.meta.url));
const oldClient = path.join(here, "..", "..", "design", "refs", "old-client.html");
const FRAME_STATES = ["frame-issues", "frame-overview", "frame-metrics"];

const reason = await browserUnavailable(here);
if (reason) console.error(`\n!!! The frame state tests did NOT run: ${reason}. !!!\n`);

const runCompare = async (args) => {
  try {
    const { stderr } = await run(process.execPath, [path.join(here, "compare.mjs"), ...args], { maxBuffer: 64 * 1024 * 1024 });
    return { code: 0, stderr };
  } catch (error) {
    return { code: error.code, stderr: error.stderr };
  }
};

describe("frame states", { skip: reason ? `frame state tests did NOT run: ${reason}` : false }, () => {
  let dir;

  before(() => {
    dir = mkdtempSync(path.join(tmpdir(), "pixel-diff-frame-"));
  });

  after(() => rmSync(dir, { recursive: true, force: true }));

  const changedBars = [
    { name: "red", css: ".top-bar { background: red !important; }" },
    { name: "hidden", css: ".top-bar { display: none !important; }" },
  ];

  for (const [index, bar] of changedBars.entries()) {
    test(`Given an old client whose top bar is ${bar.name} When comparing the frame states at the normal limit Then each of them fails`, async () => {
      // Given
      const reference = path.join(dir, `old-client-${index}.html`);
      writeFileSync(reference, readFileSync(oldClient, "utf8").replace("</head>", `<style>${bar.css}</style></head>`));
      const states = path.join(here, "states", "old-client.mjs");

      // When
      const result = await runCompare(["--reference", reference, "--states", states, "--only", FRAME_STATES.join(","), "--max-mismatch", "0.02", "--out", path.join(dir, `out-${index}`)]);

      // Then
      const failed = FRAME_STATES.filter((state) => new RegExp(`^FAIL dark ${state} `, "m").test(result.stderr));
      assert.deepEqual([result.code, failed], [1, FRAME_STATES], result.stderr);
    });
  }
});
