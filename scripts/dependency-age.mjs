#!/usr/bin/env node
// Fails when the working tree adds npm package or Go module versions published under 7 days ago, compared with a base ref.
// Usage: node scripts/dependency-age.mjs npm|go <base-ref>   (run from the repo root)
// Exit 0: every new version is old enough. Exit 1: young versions, one line each. Exit 2: any error.
import { execFileSync } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";

const COOLDOWN_DAYS = 7;
const DAY_MS = 24 * 60 * 60 * 1000;
const EXCEPTIONS_FILE = "dependency-cooldown-exceptions.txt";
const FETCH_CONCURRENCY = 8;
const NPMRC_SETTING = "min-release-age";

function git(args) {
  return execFileSync("git", args, { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"], maxBuffer: 1 << 28 });
}

function gitSucceeds(args) {
  try {
    git(args);
    return true;
  } catch {
    return false;
  }
}

function parseExceptions(text) {
  const keys = new Set();
  text.split("\n").forEach((raw, i) => {
    const line = raw.trim();
    if (line === "" || line.startsWith("#")) return;
    const [name, version, ...reason] = line.split(/\s+/);
    if (!version || reason.length === 0) {
      throw new Error(`${EXCEPTIONS_FILE}:${i + 1}: want "<package> <version> <reason>", got "${line}"`);
    }
    keys.add(`${name}@${version}`);
  });
  return keys;
}

// A registry tarball URL looks like https://<registry>/<name>/-/<file>.tgz; git and other https sources do not.
// npm leaves resolved out of registry entries with omit-lockfile-registry-resolved, so a missing one is the registry.
function isFromRegistry(resolved) {
  if (resolved === undefined) return true;
  if (typeof resolved !== "string") return false;
  let url;
  try {
    url = new URL(resolved);
  } catch {
    return false;
  }
  return url.protocol === "https:" && url.pathname.includes("/-/") && url.pathname.endsWith(".tgz");
}

function registryPackages(lockText, label) {
  let lock;
  try {
    lock = JSON.parse(lockText);
  } catch (err) {
    throw new Error(`${label}: not valid JSON: ${err.message}`);
  }
  if (!lock || typeof lock.packages !== "object" || lock.packages === null) {
    throw new Error(`${label}: no "packages" map; want lockfileVersion 3`);
  }
  const pairs = new Map();
  for (const [key, entry] of Object.entries(lock.packages)) {
    if (key === "" || entry.link === true || entry.inBundle === true || !isFromRegistry(entry.resolved)) continue;
    const name = entry.name ?? key.slice(key.lastIndexOf("node_modules/") + "node_modules/".length);
    if (!name || !entry.version) throw new Error(`${label}: entry "${key}" has no name or version`);
    pairs.set(`${name}@${entry.version}`, { name, version: entry.version });
  }
  return pairs;
}

async function publishTimes(registry, name) {
  const url = `${registry.replace(/\/+$/, "")}/${name.replaceAll("/", "%2f")}`;
  let res;
  try {
    res = await fetch(url, { headers: { accept: "application/json" } });
  } catch (err) {
    throw new Error(`fetch ${url}: ${err.message}`);
  }
  if (!res.ok) throw new Error(`fetch ${url}: HTTP ${res.status}`);
  const body = await res.json();
  if (!body || typeof body.time !== "object" || body.time === null) throw new Error(`fetch ${url}: no "time" field`);
  return body.time;
}

async function mapLimited(items, limit, fn) {
  const results = new Array(items.length);
  let next = 0;
  const workers = Array.from({ length: Math.min(limit, items.length) }, async () => {
    while (next < items.length) {
      const i = next++;
      results[i] = await fn(items[i]);
    }
  });
  await Promise.all(workers);
  return results;
}

// Each pair is { source, name, version }; publishTime(pair) resolves to the raw publish time from the registry.
async function reportYoung(pairs, publishTime, kind) {
  const times = await mapLimited(pairs, FETCH_CONCURRENCY, publishTime);
  const now = Date.now();
  const young = [];
  pairs.forEach((p, i) => {
    const published = Date.parse(times[i]);
    if (Number.isNaN(published)) throw new Error(`${p.name}@${p.version}: registry gives no publish time`);
    const ageMs = now - published;
    if (ageMs < COOLDOWN_DAYS * DAY_MS) young.push({ ...p, published: times[i], days: ageMs / DAY_MS });
  });

  for (const y of young) {
    console.log(`${y.source}: ${y.name} ${y.version} published ${y.published} (${y.days.toFixed(1)} days ago)`);
  }
  if (young.length > 0) {
    console.log(
      `${young.length} version(s) younger than ${COOLDOWN_DAYS} days. Wait, or add ` +
        `"<package> <version> <reason>" to ${EXCEPTIONS_FILE}.`,
    );
    return 1;
  }
  console.log(`dependency-age: ${pairs.length} new ${kind} version(s), none younger than ${COOLDOWN_DAYS} days`);
  return 0;
}

function verifyBaseRef(baseRef) {
  if (!gitSucceeds(["rev-parse", "--verify", "--quiet", `${baseRef}^{commit}`])) {
    throw new Error(`base ref "${baseRef}" is not a commit`);
  }
}

function readAtBase(baseRef, path) {
  return gitSucceeds(["cat-file", "-e", `${baseRef}:${path}`]) ? git(["show", `${baseRef}:${path}`]) : null;
}

// Pairs in head and not in base, without the excepted ones; head and base map "<name>@<version>" to { name, version }.
function newPairs(source, head, base, exceptions) {
  return [...head]
    .filter(([key]) => !base.has(key) && !exceptions.has(key))
    .map(([, pair]) => ({ source, ...pair }));
}

// npm reads .npmrc as ini, which allows spaces around "=".
function hasCooldownSetting(npmrcText) {
  return npmrcText.split("\n").some((raw) => {
    const [key, ...value] = raw.split("=");
    return key.trim() === NPMRC_SETTING && value.join("=").trim() === String(COOLDOWN_DAYS);
  });
}

// So that `npm install` only picks versions past the cooldown, every lockfile folder needs its own .npmrc with it.
function foldersWithoutCooldownSetting(lockfiles) {
  return lockfiles
    .map((path) => dirname(path))
    .filter((dir) => {
      const npmrc = join(dir, ".npmrc");
      return !existsSync(npmrc) || !hasCooldownSetting(readFileSync(npmrc, "utf8"));
    });
}

async function checkNpm(baseRef) {
  verifyBaseRef(baseRef);
  const exceptions = parseExceptions(readFileSync(EXCEPTIONS_FILE, "utf8"));
  const lockfiles = git(["ls-files", "*package-lock.json"]).split("\n").filter(Boolean);

  const unset = foldersWithoutCooldownSetting(lockfiles);
  if (unset.length > 0) {
    for (const dir of unset) console.log(`${dir}: no .npmrc with ${NPMRC_SETTING}=${COOLDOWN_DAYS}`);
    console.log(`Add an .npmrc with the line "${NPMRC_SETTING}=${COOLDOWN_DAYS}" next to each package-lock.json.`);
    return 1;
  }

  const toCheck = [];
  for (const path of lockfiles) {
    const head = registryPackages(readFileSync(path, "utf8"), path);
    const baseText = readAtBase(baseRef, path);
    const base = baseText === null ? new Map() : registryPackages(baseText, `${baseRef}:${path}`);
    toCheck.push(...newPairs(path, head, base, exceptions));
  }

  const registry = process.env.NPM_REGISTRY_URL || "https://registry.npmjs.org";
  const timesByName = new Map();
  const publishTime = async (p) => {
    if (!timesByName.has(p.name)) timesByName.set(p.name, publishTimes(registry, p.name));
    return (await timesByName.get(p.name))[p.version];
  };
  return reportYoung(toCheck, publishTime, "npm");
}

// Reads the module versions a go.mod pulls from the proxy: its requires, indirect ones included, and the targets of
// replace directives that name a version rather than a local directory.
function goModuleVersions(text, label) {
  const pairs = new Map();
  const add = { require: addGoRequire, replace: addGoReplacement };
  let block = null;
  text.split("\n").forEach((raw, i) => {
    const line = raw.replace(/\/\/.*$/, "").trim();
    if (line === "") return;
    const where = `${label}:${i + 1}`;
    if (block !== null) {
      if (line === ")") block = null;
      else add[block]?.(pairs, line, where);
      return;
    }
    const [verb, ...rest] = line.split(/\s+/);
    if (rest.length === 1 && rest[0] === "(") block = verb;
    else add[verb]?.(pairs, rest.join(" "), where);
  });
  if (block !== null) throw new Error(`${label}: "${block} (" block is never closed`);
  return pairs;
}

const unquote = (f) => f.replace(/^"(.*)"$/, "$1");

function addGoRequire(pairs, spec, where) {
  const fields = spec.split(/\s+/).map(unquote);
  if (fields.length !== 2) throw new Error(`${where}: want "<module> <version>", got "${spec}"`);
  const [name, version] = fields;
  pairs.set(`${name}@${version}`, { name, version });
}

function addGoReplacement(pairs, spec, where) {
  const sides = spec.split("=>");
  if (sides.length !== 2) throw new Error(`${where}: want "<module> [<version>] => <target> [<version>]", got "${spec}"`);
  const target = sides[1].trim().split(/\s+/).map(unquote);
  if (target.length === 1) return;
  if (target.length !== 2) throw new Error(`${where}: want "<module> <version>" after "=>", got "${sides[1].trim()}"`);
  const [name, version] = target;
  pairs.set(`${name}@${version}`, { name, version });
}

// The module proxy's case-encoding: https://go.dev/ref/mod#goproxy-protocol
function proxyEscape(s) {
  return s.replace(/[A-Z]/g, (c) => `!${c.toLowerCase()}`);
}

async function goPublishTime(proxy, { name, version }) {
  const url = `${proxy.replace(/\/+$/, "")}/${proxyEscape(name)}/@v/${proxyEscape(version)}.info`;
  let res;
  try {
    res = await fetch(url, { headers: { accept: "application/json" } });
  } catch (err) {
    throw new Error(`fetch ${url}: ${err.message}`);
  }
  if (!res.ok) throw new Error(`fetch ${url}: HTTP ${res.status}`);
  const body = await res.json();
  if (!body || typeof body.Time !== "string") throw new Error(`fetch ${url}: no "Time" field`);
  return body.Time;
}

async function checkGo(baseRef) {
  verifyBaseRef(baseRef);
  const exceptions = parseExceptions(readFileSync(EXCEPTIONS_FILE, "utf8"));
  const head = goModuleVersions(readFileSync("go.mod", "utf8"), "go.mod");
  const baseText = readAtBase(baseRef, "go.mod");
  const base = baseText === null ? new Map() : goModuleVersions(baseText, `${baseRef}:go.mod`);
  const toCheck = newPairs("go.mod", head, base, exceptions);

  const proxy = process.env.GOPROXY_URL || "https://proxy.golang.org";
  return reportYoung(toCheck, (p) => goPublishTime(proxy, p), "Go module");
}

async function main(argv) {
  const [ecosystem, baseRef, ...rest] = argv;
  const checks = { npm: checkNpm, go: checkGo };
  if (!Object.hasOwn(checks, ecosystem) || !baseRef || rest.length > 0) {
    throw new Error("usage: node scripts/dependency-age.mjs npm|go <base-ref>");
  }
  return checks[ecosystem](baseRef);
}

try {
  process.exitCode = await main(process.argv.slice(2));
} catch (err) {
  console.error(`dependency-age: ${err.message}`);
  process.exitCode = 2;
}
