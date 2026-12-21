type Style = "plain" | "bold" | "code" | "link";

// u0 is the cumulative unit offset where the token starts; the token is on screen once the reveal position passes it.
export interface Tok {
  u0: number;
  weight: number;
  text: string;
  style: Style;
  href?: string;
}

export type Block =
  | { kind: "p"; lines: Tok[][] }
  | { kind: "h"; line: Tok[] }
  | { kind: "ul"; items: Tok[][] }
  | { kind: "code"; lang: string; lines: Tok[] }
  | { kind: "hr"; u0: number };

export interface Parsed {
  blocks: Block[];
  total: number;
}

const LINK = /^\[([^\]]+)\]\(([^)\s]+)\)$/;
const WORD = /\S+\s*|\s+/g;
const FENCE = /^ *(?=(`{3,}|~{3,}))\1(.*)$/;
const HEADING = /^(#{1,3}) +(\S.*)$/;
const BULLET = /^\s*[-*] (.*)$/;
const RULE = /^\s*---\s*$/;
const MARKER_START = /^\s*(?:[-*]|--|#{1,3}|`{1,2})\s*$/;
const CODE_CHARS_PER_UNIT = 10;

function safeHref(href: string): string | null {
  try {
    const url = new URL(href);
    return url.protocol === "http:" || url.protocol === "https:" ? url.href : null;
  } catch {
    return null;
  }
}

interface Run {
  style: Style;
  text: string;
  href?: string;
}

interface InlineMatch {
  index: number;
  token: string;
}

function hrefStop(line: string, from: number): number {
  let k = from;
  while (k < line.length && line[k] !== ")" && !/\s/.test(line.charAt(k))) k++;
  return k;
}

function delimitedEnd(line: string, i: number): number {
  if (line.startsWith("**", i)) {
    const j = line.indexOf("*", i + 2);
    return j > i + 2 && line[j + 1] === "*" ? j + 2 : -1;
  }
  if (line[i] === "`") {
    const j = line.indexOf("`", i + 1);
    return j > i + 1 ? j + 1 : -1;
  }
  return -1;
}

// Same tokens as /\*\*[^*]+\*\*|`[^`]+`|\[[^\]]+\]\([^)\s]+\)/g in linear time: failed link scans are not repeated.
function inlineMatches(line: string): InlineMatch[] {
  const matches: InlineMatch[] = [];
  let linkFailBefore = 0;
  let hrefFrom = -1;
  let hrefEnd = -1;
  let i = 0;
  while (i < line.length) {
    let end = delimitedEnd(line, i);
    if (end < 0 && line[i] === "[" && i >= linkFailBefore) {
      const j = line.indexOf("]", i + 1);
      if (j > i + 1 && line[j + 1] === "(") {
        if (j + 2 < hrefFrom || j + 2 > hrefEnd) hrefEnd = hrefStop(line, j + 2);
        hrefFrom = j + 2;
        if (hrefEnd > j + 2 && line[hrefEnd] === ")") end = hrefEnd + 1;
      }
      if (end < 0) linkFailBefore = j < 0 ? line.length : j;
    }
    if (end < 0) i++;
    else {
      matches.push({ index: i, token: line.slice(i, end) });
      i = end;
    }
  }
  return matches;
}

function boldTailStart(rest: string): number {
  const n = rest.length;
  const trailingStar = rest.endsWith("*");
  const p = rest.lastIndexOf("*", (trailingStar ? n - 1 : n) - 1);
  if (p >= 1 && rest[p - 1] === "*") return p - 1;
  return p === n - 2 && trailingStar ? p : -1;
}

function linkTailStart(rest: string): number {
  let cleanFrom = rest.length;
  while (cleanFrom > 0 && rest[cleanFrom - 1] !== ")" && !/\s/.test(rest.charAt(cleanFrom - 1))) cleanFrom--;
  let nextClose = -1;
  let start = -1;
  for (let i = rest.length - 1; i >= 0; i--) {
    if (rest[i] === "]") nextClose = i;
    else if (rest[i] === "[") {
      const hrefFrom = nextClose >= 0 && rest[nextClose + 1] === "(" ? nextClose + 2 : nextClose + 1;
      if (nextClose < 0 || hrefFrom >= cleanFrom) start = i;
    }
  }
  return start;
}

// Same index as rest.search(/\*\*[^*]*\*?$|`[^`]*$|\*$|\[[^\]]*(?:\]\(?[^)\s]*)?$/) in linear time.
function openTailStart(rest: string): number {
  const starts = [rest.lastIndexOf("`"), rest.endsWith("*") ? rest.length - 1 : -1, boldTailStart(rest), linkTailStart(rest)];
  const found = starts.filter((start) => start >= 0);
  return found.length === 0 ? -1 : Math.min(...found);
}

// While a line is still arriving, an opener without its closer and a word that may still grow are left out.
function runsOf(line: string, arriving: boolean): Run[] {
  const runs: Run[] = [];
  let last = 0;
  for (const match of inlineMatches(line)) {
    const token = match.token;
    if (match.index > last) runs.push({ style: "plain", text: line.slice(last, match.index) });
    if (token.startsWith("**")) runs.push({ style: "bold", text: token.slice(2, -2) });
    else if (token.startsWith("`")) runs.push({ style: "code", text: token.slice(1, -1) });
    else {
      const [, label = "", href = ""] = LINK.exec(token) ?? [];
      const safe = safeHref(href);
      runs.push(safe ? { style: "link", text: label, href: safe } : { style: "plain", text: label });
    }
    last = match.index + token.length;
  }
  let rest = line.slice(last);
  if (arriving) {
    const cut = openTailStart(rest);
    if (cut >= 0) rest = rest.slice(0, cut);
    if (rest !== "" && !/\s$/.test(rest)) rest = rest.replace(/\S+$/, "");
  }
  if (rest !== "") runs.push({ style: "plain", text: rest });
  return runs;
}

interface Cursor {
  u: number;
}

function lineTokens(runs: Run[], cursor: Cursor): Tok[] {
  const out: Tok[] = [];
  const push = (style: Style, text: string, weight: number, href?: string) => {
    out.push({ u0: cursor.u, weight, text, style, ...(href === undefined ? {} : { href }) });
    cursor.u += weight;
  };
  for (const run of runs) {
    if (run.style === "code" || run.style === "link") push(run.style, run.text, 1, run.href);
    else for (const word of run.text.match(WORD) ?? []) push(run.style, word, word.trim() === "" ? 0 : 1);
  }
  return out;
}

type Draft =
  | { kind: "p"; lines: string[]; arriving: boolean }
  | { kind: "h"; text: string; arriving: boolean }
  | { kind: "ul"; items: string[]; arriving: boolean }
  | { kind: "code"; lang: string; lines: string[] }
  | { kind: "hr" };

function draftsOf(source: string, complete: boolean): Draft[] {
  const lines = source.replace(/\r/g, "").split("\n");
  const lastIndex = lines.length - 1;
  const drafts: Draft[] = [];
  let open: Draft | null = null;
  let fence: string | null = null;

  lines.forEach((line, i) => {
    const arriving = !complete && i === lastIndex;
    if (fence !== null) {
      const [, marker = "", rest = ""] = FENCE.exec(line) ?? [];
      if (marker !== "" && rest.trim() === "" && marker.startsWith(fence.charAt(0)) && marker.length >= fence.length) fence = null;
      else if (!arriving) {
        const code = drafts.at(-1);
        if (code?.kind === "code") code.lines.push(line);
      }
      return;
    }
    const opener = FENCE.exec(line);
    if (opener && !(opener[1]?.startsWith("`") && opener[2]?.includes("`"))) {
      open = null;
      if (arriving) return;
      fence = opener[1] ?? "```";
      drafts.push({ kind: "code", lang: (opener[2] ?? "").trim().split(/\s+/)[0] ?? "", lines: [] });
      return;
    }
    if (line.trim() === "" || (arriving && MARKER_START.test(line))) {
      open = null;
      return;
    }
    const heading = HEADING.exec(line);
    if (heading) {
      open = null;
      drafts.push({ kind: "h", text: heading[2] ?? "", arriving });
      return;
    }
    if (RULE.test(line)) {
      open = null;
      drafts.push({ kind: "hr" });
      return;
    }
    const bullet = BULLET.exec(line);
    if (bullet) {
      if (open?.kind === "ul") {
        open.items.push(bullet[1] ?? "");
        open.arriving = arriving;
      } else {
        open = { kind: "ul", items: [bullet[1] ?? ""], arriving };
        drafts.push(open);
      }
      return;
    }
    if (open?.kind === "p") {
      open.lines.push(line);
      open.arriving = arriving;
    } else {
      open = { kind: "p", lines: [line], arriving };
      drafts.push(open);
    }
  });
  return drafts;
}

// Reads the Markdown subset the page renders into blocks of tokens. A token is only released once its formatting is
// settled, so a prefix of the text always yields a prefix of the tokens. `complete` is false while the text still grows.
export function parseReply(source: string, complete: boolean): Parsed {
  const cursor: Cursor = { u: 0 };
  const blocks: Block[] = [];
  const arrivingAt = (draft: { arriving: boolean }, index: number, count: number) => draft.arriving && index === count - 1;

  for (const draft of draftsOf(source, complete)) {
    if (draft.kind === "hr") blocks.push({ kind: "hr", u0: cursor.u });
    else if (draft.kind === "h") blocks.push({ kind: "h", line: lineTokens(runsOf(draft.text, draft.arriving), cursor) });
    else if (draft.kind === "p") {
      const lines = draft.lines.map((line, i) => lineTokens(runsOf(line, arrivingAt(draft, i, draft.lines.length)), cursor));
      blocks.push({ kind: "p", lines });
    } else if (draft.kind === "ul") {
      const items = draft.items.map((item, i) => lineTokens(runsOf(item, arrivingAt(draft, i, draft.items.length)), cursor));
      blocks.push({ kind: "ul", items });
    } else {
      const lines = draft.lines.map((text): Tok => {
        const tok: Tok = { u0: cursor.u, weight: Math.max(1, Math.ceil(text.length / CODE_CHARS_PER_UNIT)), text, style: "plain" };
        cursor.u += tok.weight;
        return tok;
      });
      blocks.push({ kind: "code", lang: draft.lang, lines });
    }
  }
  return { blocks, total: cursor.u };
}

export function allTokens(parsed: Parsed): Tok[] {
  return parsed.blocks.flatMap((block): Tok[] => {
    if (block.kind === "p") return block.lines.flat();
    if (block.kind === "ul") return block.items.flat();
    if (block.kind === "h") return block.line;
    if (block.kind === "code") return block.lines;
    return [];
  });
}

export function firstUnit(block: Block): number | null {
  if (block.kind === "hr") return block.u0;
  const first = allTokens({ blocks: [block], total: 0 })[0];
  return first ? first.u0 : null;
}
