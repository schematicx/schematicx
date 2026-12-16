import { existsSync, statSync } from "node:fs";
import { fileURLToPath } from "node:url";

const reports = ["../coverage/coverage-summary.json", "../coverage/lcov.info"].map((path) =>
  fileURLToPath(new URL(path, import.meta.url)),
);
const missing = reports.filter((path) => !existsSync(path) || statSync(path).size === 0);
if (missing.length > 0) {
  console.error(`coverage report missing or empty: ${missing.join(", ")}`);
  process.exit(1);
}
