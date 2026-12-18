import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";

const IMPORT = /^@import\s+"(\.[^"]+)";\s*$/;

// The app's CSS in cascade order: src/styles.css with each of its @import lines replaced by the file it names.
export function readStyles(entry = "src/styles.css"): string {
  const dir = dirname(entry);
  return readFileSync(entry, "utf8")
    .split("\n")
    .filter((line) => line.trim() !== "")
    .map((line) => {
      const path = IMPORT.exec(line.trim())?.[1];
      if (!path) throw new Error(`${entry} holds a line that is not a relative @import: ${line}`);
      return readFileSync(resolve(dir, path), "utf8");
    })
    .join("\n");
}
