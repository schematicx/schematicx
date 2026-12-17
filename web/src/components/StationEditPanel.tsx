import { Fragment } from "react";
import { draftTitle } from "../lib/draftMap";
import type { StationFileWire } from "../types";

export interface StationEditPanelProps {
  file: StationFileWire;
  /** Shows the file's whole text instead of its properties. */
  raw: boolean;
  /** Shows the prompt as text to edit. */
  promptEdit: boolean;
  onView: (view: { raw: boolean; promptEdit: boolean }) => void;
  onPrompt: (prompt: string) => void;
  onRaw: (text: string) => void;
  onDelete: () => void;
  onClose: () => void;
}

const inline = (line: string) =>
  line.split(/(`[^`]+`)/).map((part, i) => (part.startsWith("`") && part.endsWith("`") ? <code key={i}>{part.slice(1, -1)}</code> : <Fragment key={i}>{part}</Fragment>));

// The prompt as it reads: headings, bullet lists and paragraphs with inline code, the Markdown prompts are written in.
function Prompt({ text }: { text: string }) {
  const blocks = text.trim() === "" ? [] : text.trim().split(/\n\n+/);
  return (
    <div className="fe-prompt" data-testid="fe-prompt">
      {blocks.map((block, i) => {
        if (/^#+ /.test(block)) return <div key={i} className="md-h">{block.replace(/^#+ /, "")}</div>;
        if (block.startsWith("- ")) {
          return (
            <ul key={i}>
              {block.split("\n").map((l, j) => (
                <li key={j}>{inline(l.replace(/^- /, ""))}</li>
              ))}
            </ul>
          );
        }
        return <p key={i}>{inline(block)}</p>;
      })}
      {blocks.length === 0 && <p className="fe-tnote">No prompt yet.</p>}
    </div>
  );
}

const isWait = (file: StationFileWire) => typeof file.frontMatter.waits_for === "string" && file.prompt.trim() === "";

/** The station panel in edit mode: its prompt under Properties, or the file's whole text under Raw. */
export function StationEditPanel({ file, raw, promptEdit, onView, onPrompt, onRaw, onDelete, onClose }: StationEditPanelProps) {
  const wait = isWait(file);
  return (
    <div className="panel fe-panel" data-testid="station-panel">
      <div className="panel-head">
        <span className="fe-glyph" aria-hidden="true">
          ◆
        </span>
        <span className="panel-name">{draftTitle(file.name)}</span>
        <span className="panel-count">{wait ? "wait station" : "agent station"}</span>
        <button type="button" className="panel-close" data-testid="station-panel-close" aria-label="Close panel" onClick={onClose}>
          ✕
        </button>
      </div>
      <div className="fe-path" data-testid="fe-path">
        {file.path}
      </div>
      <div className="fe-tabs">
        <button type="button" aria-pressed={!raw} className={raw ? "fe-tab" : "fe-tab on"} data-testid="fe-tab-properties" onClick={() => onView({ raw: false, promptEdit })}>
          Properties
        </button>
        <button type="button" aria-pressed={raw} className={raw ? "fe-tab on" : "fe-tab"} data-testid="fe-tab-raw" onClick={() => onView({ raw: true, promptEdit })}>
          Raw
        </button>
      </div>
      <div className="fe-scroll">
        {raw ? (
          <textarea className="fe-raw" data-testid="fe-raw" value={file.raw} spellCheck={false} onChange={(e) => onRaw(e.target.value)} />
        ) : (
          !wait && (
            <div className="fe-prompt-block">
              <div className="fe-prompt-head">
                <span className="fe-key">prompt</span>
                {promptEdit ? (
                  <button type="button" className="fe-link" data-testid="fe-prompt-done" onClick={() => onView({ raw, promptEdit: false })}>
                    Done
                  </button>
                ) : (
                  <button type="button" className="fe-link" data-testid="fe-prompt-edit" onClick={() => onView({ raw, promptEdit: true })}>
                    Edit
                  </button>
                )}
              </div>
              {promptEdit ? (
                <textarea className="fe-prompt-text" data-testid="fe-prompt-text" value={file.prompt} spellCheck={false} onChange={(e) => onPrompt(e.target.value)} />
              ) : (
                <Prompt text={file.prompt} />
              )}
            </div>
          )
        )}
      </div>
      <div className="panel-foot">
        <button type="button" className="panel-edit" data-testid="fe-delete" onClick={onDelete}>
          Delete station
        </button>
      </div>
    </div>
  );
}
