import { Fragment, type ReactNode } from "react";
import { parseReply, type Block, type Parsed, type Tok } from "./replyTokens";

// What the reader may see of a parsed reply. `cut` is the reveal position; a token shows once it is passed.
export interface ReplyView {
  cut: number;
  total: number;
  animate: boolean;
  // Tokens below this offset render without animation, and keep doing so.
  frozenU: number;
}

export const WHOLE: ReplyView = { cut: Infinity, total: 0, animate: false, frozenU: Infinity };

const shows = (u0: number, view: ReplyView) => u0 < view.cut || view.cut >= view.total;

function tokClass(tok: Tok, view: ReplyView): string {
  if (!view.animate || tok.u0 < view.frozenU) return "tok still";
  return "tok";
}

function blockClass(u0: number, view: ReplyView): string {
  return view.animate && u0 >= view.frozenU ? "block-in" : "";
}

function TokView({ tok, view }: { tok: Tok; view: ReplyView }) {
  const className = tokClass(tok, view);
  if (tok.style === "bold") return <strong className={className}>{tok.text}</strong>;
  if (tok.style === "code") return <code className={className}>{tok.text}</code>;
  if (tok.style === "link") {
    return (
      <a className={className} href={tok.href} target="_blank" rel="noopener noreferrer">
        {tok.text}
      </a>
    );
  }
  return <span className={className}>{tok.text}</span>;
}

function Line({ tokens, view }: { tokens: Tok[]; view: ReplyView }) {
  return tokens.map((tok, i) => (shows(tok.u0, view) ? <TokView key={i} tok={tok} view={view} /> : null));
}

function lineShows(tokens: Tok[], view: ReplyView): boolean {
  const first = tokens[0];
  return first !== undefined && shows(first.u0, view);
}

function BlockView({ block, view }: { block: Block; view: ReplyView }) {
  if (block.kind === "hr") return shows(block.u0, view) ? <hr /> : null;
  if (block.kind === "h") return lineShows(block.line, view) ? <h3><Line tokens={block.line} view={view} /></h3> : null;
  if (block.kind === "p") {
    if (!lineShows(block.lines[0] ?? [], view)) return null;
    return (
      <p>
        {block.lines.map((line, j) => (
          <Fragment key={j}>
            {j > 0 && lineShows(line, view) && <br />}
            <Line tokens={line} view={view} />
          </Fragment>
        ))}
      </p>
    );
  }
  if (block.kind === "ul") {
    if (!lineShows(block.items[0] ?? [], view)) return null;
    return (
      <ul>
        {block.items.map((item, j) =>
          lineShows(item, view) ? (
            <li key={j} className={blockClass(item[0]?.u0 ?? 0, view)}>
              <Line tokens={item} view={view} />
            </li>
          ) : null,
        )}
      </ul>
    );
  }
  const first = block.lines[0];
  if (!first || !shows(first.u0, view)) return null;
  return (
    <div className={`codeblock ${blockClass(first.u0, view)}`}>
      {block.lang !== "" && <div className="codelabel">{block.lang}</div>}
      <pre>
        <code>
          {block.lines.map((tok, j) =>
            shows(tok.u0, view) ? (
              <span key={j} className={`${tokClass(tok, view)} codeline`}>
                {tok.text === "" ? " " : tok.text}
              </span>
            ) : null,
          )}
        </code>
      </pre>
    </div>
  );
}

export function ReplyBlocks({ parsed, view }: { parsed: Parsed; view: ReplyView }): ReactNode {
  return parsed.blocks.map((block, i) => <BlockView key={i} block={block} view={view} />);
}

// Paragraphs, headings, "-" lists, "---", fenced code, **bold**, `code` and http(s) links; everything else stays plain text.
export function Markdown({ source }: { source: string }) {
  return (
    <div className="md">
      <ReplyBlocks parsed={parseReply(source, true)} view={WHOLE} />
    </div>
  );
}
