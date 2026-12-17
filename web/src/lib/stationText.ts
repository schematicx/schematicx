export interface StationText {
  frontMatter: Record<string, unknown>;
  prompt: string;
}

export interface StationTextError {
  /** 1-based line of the file text. */
  line: number;
  message: string;
}

export type ParsedStation = StationText | { error: StationTextError };

class LineError extends Error {
  constructor(
    readonly line: number,
    message: string,
  ) {
    super(message);
  }
}

const FENCE = "---";
const NUMBER = /^-?\d+(\.\d+)?$/;
const KEYWORD = /^(true|false|null|~)$/i;

// The keys of docs/definition.md, in the order it lists them; a file's other keys follow in their own order.
const KEY_ORDER = ["starts_on", "tools", "next", "waits_for", "spawns", "context", "model", "provider", "time_limit", "max_visits"];

function flowText(value: unknown): string {
  if (typeof value === "string") return needsQuotes(value) ? JSON.stringify(value) : value;
  if (value === null || value === undefined) return "null";
  if (Array.isArray(value)) return `[${value.map(flowText).join(", ")}]`;
  if (typeof value === "object") {
    const pairs = Object.entries(value).map(([k, v]) => `${keyText(k)}: ${flowText(v)}`);
    return pairs.length === 0 ? "{}" : `{ ${pairs.join(", ")} }`;
  }
  return String(value);
}

function keyText(key: string): string {
  return /^[\w.-]+$/.test(key) ? key : JSON.stringify(key);
}

function needsQuotes(s: string): boolean {
  return (
    s === "" ||
    s !== s.trim() ||
    KEYWORD.test(s) ||
    NUMBER.test(s) ||
    /^[-?:,[\]{}#&*!|>'"%@`]/.test(s) ||
    /: |\s#|:$|[\n\r\t,[\]{}]/.test(s)
  );
}

function orderedKeys(frontMatter: Record<string, unknown>): string[] {
  const keys = Object.keys(frontMatter);
  return [...KEY_ORDER.filter((k) => keys.includes(k)), ...keys.filter((k) => !KEY_ORDER.includes(k))];
}

/**
 * The text of a station file: the front matter block in the key order of docs/definition.md, then the prompt. Lists
 * and maps are written in flow style, as the examples' files are.
 */
export function serializeStation(file: StationText): string {
  const lines = [FENCE, ...orderedKeys(file.frontMatter).map((key) => `${key}: ${flowText(file.frontMatter[key])}`), FENCE];
  return `${lines.join("\n")}\n${file.prompt}`;
}

/**
 * `raw` with the text after its closing fence replaced by `prompt`, so the front matter keeps its own wording; a text
 * without front matter is written anew from `frontMatter`.
 */
export function withPrompt(raw: string, frontMatter: Record<string, unknown>, prompt: string): string {
  const lines = raw.split("\n");
  const close = lines[0]?.trim() === FENCE ? lines.findIndex((line, i) => i > 0 && line.trim() === FENCE) : -1;
  if (close < 0) return serializeStation({ frontMatter, prompt });
  return `${lines.slice(0, close + 1).join("\n")}\n${prompt}`;
}

function splitTop(source: string, line: number): string[] {
  const parts: string[] = [];
  let current = "";
  let quote: string | null = null;
  let depth = 0;
  for (const ch of source) {
    if (quote !== null) {
      current += ch;
      if (ch === quote) quote = null;
    } else if (ch === '"' || ch === "'") {
      quote = ch;
      current += ch;
    } else if (ch === "[" || ch === "{") {
      depth += 1;
      current += ch;
    } else if (ch === "]" || ch === "}") {
      depth -= 1;
      current += ch;
    } else if (ch === "," && depth === 0) {
      parts.push(current);
      current = "";
    } else {
      current += ch;
    }
  }
  if (quote !== null) throw new LineError(line, "Unclosed quote");
  parts.push(current);
  return parts.map((p) => p.trim()).filter((p) => p !== "");
}

function mapColon(pair: string): number {
  let quote: string | null = null;
  for (let i = 0; i < pair.length; i += 1) {
    const ch = pair[i]!;
    if (quote !== null) {
      if (ch === "\\" && quote === '"') i += 1;
      else if (ch === quote) quote = null;
    } else if (ch === '"' || ch === "'") quote = ch;
    else if (ch === ":") return i;
  }
  return -1;
}

function parseScalar(raw: string, line: number): unknown {
  const text = raw.trim();
  if (text.startsWith('"')) {
    if (text.length < 2 || !text.endsWith('"')) throw new LineError(line, "Unclosed quote");
    try {
      return JSON.parse(text) as unknown;
    } catch {
      return text.slice(1, -1);
    }
  }
  if (text.startsWith("'")) {
    if (text.length < 2 || !text.endsWith("'")) throw new LineError(line, "Unclosed quote");
    return text.slice(1, -1).replace(/''/g, "'");
  }
  if (text.startsWith("[")) {
    if (!text.endsWith("]")) throw new LineError(line, "Unclosed list: expected a closing ]");
    return splitTop(text.slice(1, -1), line).map((item) => parseScalar(item, line));
  }
  if (text.startsWith("{")) {
    if (!text.endsWith("}")) throw new LineError(line, "Unclosed map: expected a closing }");
    const map: Record<string, unknown> = {};
    for (const pair of splitTop(text.slice(1, -1), line)) {
      const colon = mapColon(pair);
      if (colon <= 0) throw new LineError(line, "Expected key: value inside the braces");
      const key = parseScalar(pair.slice(0, colon), line);
      map[String(key)] = parseScalar(pair.slice(colon + 1), line);
    }
    return map;
  }
  const plain = text.replace(/\s+#.*$/, "");
  if (plain === "true") return true;
  if (plain === "false") return false;
  if (plain === "null" || plain === "~") return null;
  if (NUMBER.test(plain)) return Number(plain);
  return plain;
}

const isBlank = (line: string) => line.trim() === "" || line.trim().startsWith("#");
const indentOf = (line: string) => line.length - line.trimStart().length;

function parseBlock(lines: string[], first: number, last: number): { value: unknown; next: number } {
  let end = first;
  while (end < last && (isBlank(lines[end]!) || indentOf(lines[end]!) > 0)) end += 1;
  const body: number[] = [];
  for (let i = first; i < end; i += 1) if (!isBlank(lines[i]!)) body.push(i);
  const head = body[0];
  if (head === undefined) return { value: null, next: first };
  const indent = indentOf(lines[head]!);
  const isList = lines[head]!.trim() === "-" || lines[head]!.trim().startsWith("- ");
  const list: unknown[] = [];
  const map: Record<string, unknown> = {};
  for (const i of body) {
    const line = lines[i]!;
    if (indentOf(line) !== indent) throw new LineError(i + 1, "Unexpected indent");
    const text = line.trim();
    if (isList) {
      if (text !== "-" && !text.startsWith("- ")) throw new LineError(i + 1, "Expected a list item starting with -");
      const item = text.slice(1).trim();
      if (/^[^"'[{][^#]*:(\s|$)/.test(item)) {
        throw new LineError(i + 1, "A map inside a list is not supported in block style; write it as { key: value }");
      }
      list.push(parseScalar(item, i + 1));
    } else {
      const m = /^([\w.-]+):(?:[ \t]+(.*))?$/.exec(text);
      if (!m) throw new LineError(i + 1, "Expected key: value");
      if (m[1]! in map) throw new LineError(i + 1, `Duplicate key ${m[1]}`);
      map[m[1]!] = parseScalar(m[2] ?? "", i + 1);
    }
  }
  return { value: isList ? list : map, next: end };
}

function parseLines(text: string): StationText {
  const lines = text.split("\n");
  if (lines[0]!.trim() !== FENCE) throw new LineError(1, "The file must start with --- (front matter)");
  let close = -1;
  for (let i = 1; i < lines.length; i += 1) {
    if (lines[i]!.trim() === FENCE) {
      close = i;
      break;
    }
  }
  if (close < 0) throw new LineError(1, "Front matter is not closed with ---");
  const frontMatter: Record<string, unknown> = {};
  let i = 1;
  while (i < close) {
    const line = lines[i]!;
    if (isBlank(line)) {
      i += 1;
      continue;
    }
    if (indentOf(line) > 0) throw new LineError(i + 1, "Unexpected indent");
    const m = /^([\w.-]+):(?:[ \t]+(.*))?$/.exec(line.trimEnd());
    if (!m) throw new LineError(i + 1, "Expected key: value");
    const key = m[1]!;
    if (key in frontMatter) throw new LineError(i + 1, `Duplicate key ${key}`);
    const rest = (m[2] ?? "").trim();
    if (rest === "" || rest.startsWith("#")) {
      const block = parseBlock(lines, i + 1, close);
      frontMatter[key] = block.value;
      i = Math.max(block.next, i + 1);
    } else {
      if (/^[|>]/.test(rest)) throw new LineError(i + 1, "Block text (| or >) is not supported; write the value on one line");
      frontMatter[key] = parseScalar(rest, i + 1);
      i += 1;
    }
  }
  return { frontMatter, prompt: lines.slice(close + 1).join("\n") };
}

/** The front matter and prompt of a station file's text, or the first error with the line it is on. */
export function parseStation(text: string): ParsedStation {
  try {
    return parseLines(text);
  } catch (e) {
    if (e instanceof LineError) return { error: { line: e.line, message: e.message } };
    throw e;
  }
}
