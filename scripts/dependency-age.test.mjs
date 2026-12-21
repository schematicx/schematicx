// Tests scripts/dependency-age.mjs: each case builds a git repo whose base commit and working tree differ in a lockfile,
// and runs the script against a fake registry on localhost.
import assert from "node:assert/strict";
import { execFile, execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { after, before, test } from "node:test";
import { fileURLToPath } from "node:url";

const SCRIPT = join(dirname(fileURLToPath(import.meta.url)), "dependency-age.mjs");
const DAY_MS = 24 * 60 * 60 * 1000;
const daysAgo = (d) => new Date(Date.now() - d * DAY_MS).toISOString();

// name -> { versions: { version: ISO time } } or { status: code }
let registry = {};
let requests = [];
let server;
let registryUrl;
const tmp = mkdtempSync(join(tmpdir(), "dependency-age-"));
let n = 0;

before(async () => {
  server = createServer((req, res) => {
    const name = decodeURIComponent(req.url.slice(1));
    requests.push(name);
    const pkg = registry[name];
    if (!pkg || pkg.status) {
      res.writeHead(pkg?.status ?? 404).end("{}");
      return;
    }
    res.writeHead(200, { "content-type": "application/json" }).end(JSON.stringify({ name, time: pkg.versions }));
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  registryUrl = `http://127.0.0.1:${server.address().port}`;
});

after(() => {
  server.close();
  rmSync(tmp, { recursive: true, force: true });
});

function lockfile(deps) {
  const packages = { "": { name: "app", version: "1.0.0" } };
  for (const [name, version] of Object.entries(deps)) {
    const file = name.split("/").pop();
    packages[`node_modules/${name}`] = {
      version,
      resolved: `https://registry.npmjs.org/${name}/-/${file}-${version}.tgz`,
    };
  }
  return JSON.stringify({ name: "app", lockfileVersion: 3, requires: true, packages }, null, 2);
}

function write(repo, path, text) {
  mkdirSync(dirname(join(repo, path)), { recursive: true });
  writeFileSync(join(repo, path), text);
}

// makeRepo commits `base` files, then writes `head` files into the working tree and stages them.
function makeRepo({ base, head, exceptions = "# none\n" }) {
  n += 1;
  const repo = join(tmp, `repo${n}`);
  mkdirSync(repo);
  const g = (...args) => execFileSync("git", ["-c", "user.name=t", "-c", "user.email=t@example.com", ...args], { cwd: repo });
  g("init", "-q");
  write(repo, "dependency-cooldown-exceptions.txt", exceptions);
  for (const [path, text] of Object.entries(base)) write(repo, path, text);
  g("add", "-A");
  g("commit", "-q", "-m", "base");
  g("tag", "base");
  for (const [path, text] of Object.entries(head)) write(repo, path, text);
  g("add", "-A");
  return repo;
}

function run(repo) {
  requests = [];
  return new Promise((resolve) => {
    execFile(
      process.execPath,
      [SCRIPT, "npm", "base"],
      { cwd: repo, env: { ...process.env, NPM_REGISTRY_URL: registryUrl } },
      (err, stdout, stderr) => resolve({ code: err ? err.code : 0, out: stdout + stderr }),
    );
  });
}

test("a lockfile adding a version published today fails naming that package and version", async () => {
  // Given web/package-lock.json adds left-pad 2.0.0, published an hour ago
  registry = { "left-pad": { versions: { "1.0.0": daysAgo(400), "2.0.0": daysAgo(1 / 24) } } };
  const repo = makeRepo({
    base: { "web/package-lock.json": lockfile({ "left-pad": "1.0.0" }) },
    head: { "web/package-lock.json": lockfile({ "left-pad": "2.0.0" }) },
  });

  // When checking against the base
  const { code, out } = await run(repo);

  // Then it exits 1 and names the lockfile, package and version
  assert.equal(code, 1, out);
  assert.match(out, /web\/package-lock\.json: left-pad 2\.0\.0 published/);
  assert.match(out, /dependency-cooldown-exceptions\.txt/);
});

test("a young version listed in the exception file passes", async () => {
  // Given a lockfile adding left-pad 2.0.0, published today, and an exception for it
  registry = { "left-pad": { versions: { "2.0.0": daysAgo(0) } } };
  const repo = makeRepo({
    base: { "web/package-lock.json": lockfile({}) },
    head: { "web/package-lock.json": lockfile({ "left-pad": "2.0.0" }) },
    exceptions: "# header\n\nleft-pad 2.0.0 fixes a security bug we need now\n",
  });

  // When checking against the base
  const { code, out } = await run(repo);

  // Then it exits 0
  assert.equal(code, 0, out);
});

test("a version published 8 days ago passes", async () => {
  // Given a lockfile adding the scoped package @acme/widget 3.1.0, published 8 days ago
  registry = { "@acme/widget": { versions: { "3.1.0": daysAgo(8) } } };
  const repo = makeRepo({
    base: { "web/package-lock.json": lockfile({}) },
    head: { "web/package-lock.json": lockfile({ "@acme/widget": "3.1.0" }) },
  });

  // When checking against the base
  const { code, out } = await run(repo);

  // Then it exits 0
  assert.equal(code, 0, out);
});

test("a young version already in the base lockfile is not checked", async () => {
  // Given left-pad 2.0.0, published today, in both base and head, and the head adding an old package
  registry = {
    "left-pad": { versions: { "2.0.0": daysAgo(0) } },
    "is-odd": { versions: { "1.0.0": daysAgo(900) } },
  };
  const repo = makeRepo({
    base: { "web/package-lock.json": lockfile({ "left-pad": "2.0.0" }) },
    head: { "web/package-lock.json": lockfile({ "left-pad": "2.0.0", "is-odd": "1.0.0" }) },
  });

  // When checking against the base
  const { code, out } = await run(repo);

  // Then it exits 0 and the registry is never asked about left-pad
  assert.equal(code, 0, out);
  assert.ok(!requests.includes("left-pad"), `requests: ${requests}`);
});

test("a lockfile that is new on the branch has all its entries checked", async () => {
  // Given a lockfile missing on base, holding an old package and a young one
  registry = {
    "is-odd": { versions: { "1.0.0": daysAgo(900) } },
    "left-pad": { versions: { "2.0.0": daysAgo(2) } },
  };
  const repo = makeRepo({
    base: {},
    head: { "design/package-lock.json": lockfile({ "is-odd": "1.0.0", "left-pad": "2.0.0" }) },
  });

  // When checking against the base
  const { code, out } = await run(repo);

  // Then both entries are looked up and the young one fails
  assert.equal(code, 1, out);
  assert.deepEqual([...requests].sort(), ["is-odd", "left-pad"]);
  assert.match(out, /design\/package-lock\.json: left-pad 2\.0\.0/);
});

for (const status of [404, 500]) {
  test(`a registry ${status} is an error, not a pass`, async () => {
    // Given a lockfile adding a package the registry answers with HTTP status
    registry = { "left-pad": { status } };
    const repo = makeRepo({
      base: { "web/package-lock.json": lockfile({}) },
      head: { "web/package-lock.json": lockfile({ "left-pad": "2.0.0" }) },
    });

    // When checking against the base
    const { code, out } = await run(repo);

    // Then it exits non-zero, neither 0 nor the young-version code, and names the status
    assert.notEqual(code, 0, out);
    assert.notEqual(code, 1, out);
    assert.match(out, new RegExp(`HTTP ${status}`));
  });
}

test("a malformed exception line is an error naming the line", async () => {
  // Given an exception file whose third line has no reason
  registry = { "left-pad": { versions: { "2.0.0": daysAgo(900) } } };
  const repo = makeRepo({
    base: { "web/package-lock.json": lockfile({}) },
    head: { "web/package-lock.json": lockfile({ "left-pad": "2.0.0" }) },
    exceptions: "# header\n\nleft-pad 2.0.0\n",
  });

  // When checking against the base
  const { code, out } = await run(repo);

  // Then it exits non-zero and names the file and line 3
  assert.notEqual(code, 0, out);
  assert.match(out, /dependency-cooldown-exceptions\.txt:3:/);
});
