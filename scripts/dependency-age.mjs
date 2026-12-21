#!/usr/bin/env node
// Fails when the working tree adds npm package versions published under 7 days ago, compared with a base ref.
// Usage: node scripts/dependency-age.mjs npm <base-ref>   (run from the repo root)
// Exit 0: every new version is old enough. Exit 1: young versions, one line each. Exit 2: any error.
import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";

const COOLDOWN_DAYS = 7;
const DAY_MS = 24 * 60 * 60 * 1000;
const EXCEPTIONS_FILE = "dependency-cooldown-exceptions.txt";
const FETCH_CONCURRENCY = 8;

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
function isRegistryTarball(resolved) {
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
    if (key === "" || entry.link === true || !isRegistryTarball(entry.resolved)) continue;
    const name = entry.name ?? key.slice(key.lastIndexOf("node_modules/") + "node_modules/".length);
    if (!name || !entry.version) throw new Error(`${label}: entry "${key}" has no name or version`);
    pairs.set(`${name}@${entry.version}`, { name, version: entry.version });
  }
  return pairs;
}

async function publishTimes(registry, name) {
  const url = `${registry.replace(/\/+$/, "")}/${name.replace("/", "%2f")}`;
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

async function checkNpm(baseRef) {
  if (!gitSucceeds(["rev-parse", "--verify", "--quiet", `${baseRef}^{commit}`])) {
    throw new Error(`base ref "${baseRef}" is not a commit`);
  }
  const exceptions = parseExceptions(readFileSync(EXCEPTIONS_FILE, "utf8"));
  const lockfiles = git(["ls-files", "*package-lock.json"]).split("\n").filter(Boolean);

  const toCheck = [];
  for (const path of lockfiles) {
    const head = registryPackages(readFileSync(path, "utf8"), path);
    const base = gitSucceeds(["cat-file", "-e", `${baseRef}:${path}`])
      ? registryPackages(git(["show", `${baseRef}:${path}`]), `${baseRef}:${path}`)
      : new Map();
    for (const [key, pair] of head) {
      if (!base.has(key) && !exceptions.has(key)) toCheck.push({ lockfile: path, ...pair });
    }
  }

  const registry = process.env.NPM_REGISTRY_URL || "https://registry.npmjs.org";
  const names = [...new Set(toCheck.map((p) => p.name))];
  const fetched = await mapLimited(names, FETCH_CONCURRENCY, (n) => publishTimes(registry, n));
  const timesByName = new Map(names.map((n, i) => [n, fetched[i]]));

  const now = Date.now();
  const young = [];
  for (const p of toCheck) {
    const raw = timesByName.get(p.name)[p.version];
    const published = Date.parse(raw);
    if (Number.isNaN(published)) throw new Error(`${p.name}@${p.version}: registry gives no publish time`);
    const ageMs = now - published;
    if (ageMs < COOLDOWN_DAYS * DAY_MS) young.push({ ...p, published: raw, days: ageMs / DAY_MS });
  }

  for (const y of young) {
    console.log(`${y.lockfile}: ${y.name} ${y.version} published ${y.published} (${y.days.toFixed(1)} days ago)`);
  }
  if (young.length > 0) {
    console.log(
      `${young.length} version(s) younger than ${COOLDOWN_DAYS} days. Wait, or add ` +
        `"<package> <version> <reason>" to ${EXCEPTIONS_FILE}.`,
    );
    return 1;
  }
  console.log(`dependency-age: ${toCheck.length} new npm version(s), none younger than ${COOLDOWN_DAYS} days`);
  return 0;
}

async function main(argv) {
  const [ecosystem, baseRef, ...rest] = argv;
  if (ecosystem !== "npm" || !baseRef || rest.length > 0) {
    throw new Error("usage: node scripts/dependency-age.mjs npm <base-ref>");
  }
  return checkNpm(baseRef);
}

try {
  process.exitCode = await main(process.argv.slice(2));
} catch (err) {
  console.error(`dependency-age: ${err.message}`);
  process.exitCode = 2;
}
