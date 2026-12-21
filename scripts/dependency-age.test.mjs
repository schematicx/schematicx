// Tests scripts/dependency-age.mjs: each case builds a git repo whose base commit and working tree differ in a lockfile
// or go.mod, and runs the script against a fake npm registry and Go module proxy on localhost.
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

// name -> { versions: { version: ISO time } } or { status: code }; goProxy is keyed by the proxy-escaped module path.
let registry = {};
let goProxy = {};
let requests = [];
let server;
let registryUrl;
const tmp = mkdtempSync(join(tmpdir(), "dependency-age-"));
let n = 0;

before(async () => {
  server = createServer((req, res) => {
    const name = decodeURIComponent(req.url.slice(1));
    requests.push(name);
    const at = name.indexOf("/@v/");
    const info = at > 0 && name.endsWith(".info") ? [name.slice(0, at), name.slice(at + 4, -".info".length)] : null;
    const pkg = info ? goProxy[info[0]] : registry[name];
    const time = info ? pkg?.versions?.[info[1]] : pkg?.versions;
    if (time === undefined) {
      res.writeHead(pkg?.status ?? 404).end("{}");
      return;
    }
    const body = info ? { Version: info[1], Time: time } : { name, time };
    res.writeHead(200, { "content-type": "application/json" }).end(JSON.stringify(body));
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

// makeRepo commits `base` files, then writes `head` files into the working tree and stages them. Unless `npmrc` is
// false, each lockfile folder gets an .npmrc with min-release-age=7 in the base when neither side gives one.
function makeRepo({ base, head, exceptions = "# none\n", npmrc = true }) {
  n += 1;
  const repo = join(tmp, `repo${n}`);
  mkdirSync(repo);
  const g = (...args) => execFileSync("git", ["-c", "user.name=t", "-c", "user.email=t@example.com", ...args], { cwd: repo });
  g("init", "-q");
  write(repo, "dependency-cooldown-exceptions.txt", exceptions);
  if (npmrc) {
    for (const path of Object.keys({ ...base, ...head }).filter((p) => p.endsWith("package-lock.json"))) {
      const rc = join(dirname(path), ".npmrc");
      if (!(rc in base) && !(rc in head)) write(repo, rc, "min-release-age=7\n");
    }
  }
  for (const [path, text] of Object.entries(base)) write(repo, path, text);
  g("add", "-A");
  g("commit", "-q", "-m", "base");
  g("tag", "base");
  for (const [path, text] of Object.entries(head)) write(repo, path, text);
  g("add", "-A");
  return repo;
}

function goMod(requires) {
  const lines = Object.entries(requires).map(([mod, version]) => `\t${mod} ${version}`);
  return `module example.com/app\n\ngo 1.27\n\ntoolchain go1.27.5\n\nrequire (\n${lines.join("\n")}\n)\n`;
}

function run(repo, ecosystem = "npm") {
  requests = [];
  return new Promise((resolve) => {
    execFile(
      process.execPath,
      [SCRIPT, ecosystem, "base"],
      { cwd: repo, env: { ...process.env, NPM_REGISTRY_URL: registryUrl, GOPROXY_URL: registryUrl } },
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

test("a lockfile folder without an .npmrc fails naming that folder", async () => {
  // Given web/ has an .npmrc with the setting and web/pixel-diff/ has a lockfile but no .npmrc
  registry = {};
  const repo = makeRepo({
    base: {
      "web/package-lock.json": lockfile({}),
      "web/.npmrc": "min-release-age=7\n",
      "web/pixel-diff/package-lock.json": lockfile({}),
    },
    head: {},
    npmrc: false,
  });

  // When checking against the base
  const { code, out } = await run(repo);

  // Then it exits 1 and names web/pixel-diff and not web
  assert.equal(code, 1, out);
  assert.match(out, /^web\/pixel-diff: no \.npmrc with min-release-age=7$/m);
  assert.doesNotMatch(out, /^web: /m);
});

test("a lockfile folder whose .npmrc lacks min-release-age=7 fails naming that folder", async () => {
  // Given design/ has a lockfile and an .npmrc setting only a shorter min-release-age
  registry = {};
  const repo = makeRepo({
    base: { "design/package-lock.json": lockfile({}) },
    head: { "design/.npmrc": "fund=false\nmin-release-age=1\n" },
    npmrc: false,
  });

  // When checking against the base
  const { code, out } = await run(repo);

  // Then it exits 1 and names design
  assert.equal(code, 1, out);
  assert.match(out, /^design: no \.npmrc with min-release-age=7$/m);
});

test("lockfile folders whose .npmrc sets min-release-age=7 pass", async () => {
  // Given two lockfile folders, each with an .npmrc holding the setting among other lines
  registry = {};
  const repo = makeRepo({
    base: {
      "web/package-lock.json": lockfile({}),
      "web/.npmrc": "# cooldown\nmin-release-age=7\n",
      "design/package-lock.json": lockfile({}),
      "design/.npmrc": "fund=false\nmin-release-age = 7\n",
    },
    head: {},
    npmrc: false,
  });

  // When checking against the base
  const { code, out } = await run(repo);

  // Then it exits 0
  assert.equal(code, 0, out);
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

test("a go.mod bumping a module to a version published today fails naming that module and version", async () => {
  // Given go.mod bumps golang.org/x/text from v0.20.0 to v0.21.0, published an hour ago
  goProxy = { "golang.org/x/text": { versions: { "v0.20.0": daysAgo(400), "v0.21.0": daysAgo(1 / 24) } } };
  const repo = makeRepo({
    base: { "go.mod": goMod({ "golang.org/x/text": "v0.20.0" }) },
    head: { "go.mod": goMod({ "golang.org/x/text": "v0.21.0" }) },
  });

  // When checking Go modules against the base
  const { code, out } = await run(repo, "go");

  // Then it exits 1 and names go.mod, the module and the version
  assert.equal(code, 1, out);
  assert.match(out, /go\.mod: golang\.org\/x\/text v0\.21\.0 published/);
});

test("a lockfile entry without a resolved URL is checked as a registry version", async () => {
  // Given a lockfile adding left-pad 2.0.0, published today, written as npm does with omit-lockfile-registry-resolved
  registry = { "left-pad": { versions: { "2.0.0": daysAgo(0) } } };
  const head = JSON.parse(lockfile({}));
  head.packages["node_modules/left-pad"] = { version: "2.0.0", integrity: "sha512-x" };
  const repo = makeRepo({
    base: { "web/package-lock.json": lockfile({}) },
    head: { "web/package-lock.json": JSON.stringify(head, null, 2) },
  });

  // When checking against the base
  const { code, out } = await run(repo);

  // Then it exits 1 and names left-pad 2.0.0
  assert.equal(code, 1, out);
  assert.match(out, /web\/package-lock\.json: left-pad 2\.0\.0 published/);
});

test("a go.mod replace to a module version published today fails naming the replacement", async () => {
  // Given go.mod keeps its require and adds a replace of golang.org/x/sys by a version published today
  goProxy = { "example.com/sys-fork": { versions: { "v0.50.0": daysAgo(0) } } };
  const base = goMod({ "golang.org/x/sys": "v0.40.0" });
  const repo = makeRepo({
    base: { "go.mod": base },
    head: { "go.mod": `${base}\nreplace golang.org/x/sys => example.com/sys-fork v0.50.0\n` },
  });

  // When checking Go modules against the base
  const { code, out } = await run(repo, "go");

  // Then it exits 1 and names the replacement module and version
  assert.equal(code, 1, out);
  assert.match(out, /go\.mod: example\.com\/sys-fork v0\.50\.0 published/);
});

test("a go.mod replace by a local directory is not requested", async () => {
  // Given go.mod adds a replace of golang.org/x/sys by a local directory, in a replace block
  goProxy = {};
  const base = goMod({ "golang.org/x/sys": "v0.40.0" });
  const repo = makeRepo({
    base: { "go.mod": base },
    head: { "go.mod": `${base}\nreplace (\n\tgolang.org/x/sys v0.40.0 => ../sys\n)\n` },
  });

  // When checking Go modules against the base
  const { code, out } = await run(repo, "go");

  // Then it exits 0 without asking the proxy
  assert.equal(code, 0, out);
  assert.deepEqual(requests, []);
});

test("a go.mod adding a module published today fails, in a single-line require and with // indirect", async () => {
  // Given go.mod adds example.com/fresh v1.0.0 as an indirect single-line require, published today
  goProxy = { "example.com/fresh": { versions: { "v1.0.0": daysAgo(0) } } };
  const repo = makeRepo({
    base: { "go.mod": "module example.com/app\n\ngo 1.27\n" },
    head: { "go.mod": "module example.com/app\n\ngo 1.27\n\nrequire example.com/fresh v1.0.0 // indirect\n" },
  });

  // When checking Go modules against the base
  const { code, out } = await run(repo, "go");

  // Then it exits 1 and names the module and version
  assert.equal(code, 1, out);
  assert.match(out, /go\.mod: example\.com\/fresh v1\.0\.0 published/);
});

test("a young Go module version listed in the exception file passes", async () => {
  // Given go.mod adds golang.org/x/text v0.21.0, published today, and an exception for it
  goProxy = { "golang.org/x/text": { versions: { "v0.21.0": daysAgo(0) } } };
  const repo = makeRepo({
    base: { "go.mod": goMod({}) },
    head: { "go.mod": goMod({ "golang.org/x/text": "v0.21.0" }) },
    exceptions: "golang.org/x/text v0.21.0 fixes a security bug we need now\n",
  });

  // When checking Go modules against the base
  const { code, out } = await run(repo, "go");

  // Then it exits 0
  assert.equal(code, 0, out);
});

test("a Go module version published 8 days ago passes", async () => {
  // Given go.mod adds golang.org/x/text v0.21.0, published 8 days ago
  goProxy = { "golang.org/x/text": { versions: { "v0.21.0": daysAgo(8) } } };
  const repo = makeRepo({
    base: { "go.mod": goMod({}) },
    head: { "go.mod": goMod({ "golang.org/x/text": "v0.21.0" }) },
  });

  // When checking Go modules against the base
  const { code, out } = await run(repo, "go");

  // Then it exits 0
  assert.equal(code, 0, out);
});

test("a young Go module version already in the base go.mod is not requested", async () => {
  // Given example.com/fresh v1.0.0, published today, in both base and head, and the head adding an old module
  goProxy = {
    "example.com/fresh": { versions: { "v1.0.0": daysAgo(0) } },
    "example.com/old": { versions: { "v2.3.0": daysAgo(900) } },
  };
  const repo = makeRepo({
    base: { "go.mod": goMod({ "example.com/fresh": "v1.0.0" }) },
    head: { "go.mod": goMod({ "example.com/fresh": "v1.0.0", "example.com/old": "v2.3.0" }) },
  });

  // When checking Go modules against the base
  const { code, out } = await run(repo, "go");

  // Then it exits 0 and only the old module is requested
  assert.equal(code, 0, out);
  assert.deepEqual(requests, ["example.com/old/@v/v2.3.0.info"]);
});

test("an uppercase Go module path is requested in the proxy's !-escaped form", async () => {
  // Given go.mod adds github.com/BurntSushi/toml v1.4.0, which the proxy knows only under its escaped path
  goProxy = { "github.com/!burnt!sushi/toml": { versions: { "v1.4.0": daysAgo(30) } } };
  const repo = makeRepo({
    base: { "go.mod": goMod({}) },
    head: { "go.mod": goMod({ "github.com/BurntSushi/toml": "v1.4.0" }) },
  });

  // When checking Go modules against the base
  const { code, out } = await run(repo, "go");

  // Then it exits 0 after requesting the escaped path
  assert.equal(code, 0, out);
  assert.deepEqual(requests, ["github.com/!burnt!sushi/toml/@v/v1.4.0.info"]);
});

test("a Go module proxy 404 is an error, not a pass", async () => {
  // Given go.mod adds a module the proxy does not know
  goProxy = {};
  const repo = makeRepo({
    base: { "go.mod": goMod({}) },
    head: { "go.mod": goMod({ "example.com/missing": "v1.0.0" }) },
  });

  // When checking Go modules against the base
  const { code, out } = await run(repo, "go");

  // Then it exits non-zero, neither 0 nor the young-version code, and names the status
  assert.notEqual(code, 0, out);
  assert.notEqual(code, 1, out);
  assert.match(out, /HTTP 404/);
});

test("a Go module proxy answer without Time is an error, not a pass", async () => {
  // Given go.mod adds a module whose .info has no Time field
  goProxy = { "example.com/odd": { versions: { "v1.0.0": "" } } };
  const repo = makeRepo({
    base: { "go.mod": goMod({}) },
    head: { "go.mod": goMod({ "example.com/odd": "v1.0.0" }) },
  });

  // When checking Go modules against the base
  const { code, out } = await run(repo, "go");

  // Then it exits non-zero and says the proxy gave no publish time
  assert.notEqual(code, 0, out);
  assert.notEqual(code, 1, out);
  assert.match(out, /example\.com\/odd@v1\.0\.0: registry gives no publish time/);
});
