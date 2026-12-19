import { Fragment, useEffect, useRef, useState, type ReactNode } from "react";
import { connectNext, outcomesOf, removeOutcome, renameOutcome, retargetOutcome } from "../lib/draftMap";
import { Markdown } from "../lib/markdown";
import { serializeStation, type StationTextError } from "../lib/stationText";
import { cleanText } from "../lib/text";
import type { DraftProblem } from "../lib/draftProblems";
import { StationStartsOn } from "./StationStartsOn";
import type { StationFile } from "../issueTypes";

export type StationPatch = Record<string, unknown>;

type Kind = "agent" | "wait" | "terminal";
type Field =
  | { key: string; label: string; type: "text" | "number" }
  | { key: string; label: string; type: "menu"; options: { value: string; label: string }[] };

const option = (value: string, label = value) => ({ value, label });
const FLAG = [option("true"), option("false")];

const LABEL: Field = { key: "label", label: "label", type: "text" };
const ROLE: Field = { key: "role", label: "role", type: "menu", options: [option("", "—"), option("spec"), option("review"), option("merge")] };
const WORKSPACE: Field = { key: "workspace", label: "workspace", type: "menu", options: [option("", "—"), option("clone-readonly"), option("worktree")] };
const WAITS_FOR: Field = {
  key: "waits_for",
  label: "waits_for",
  type: "menu",
  options: ["spec_pr_merged", "spec_pr_approved", "pr_merged", "person_approval", "person_reply"].map((v) => option(v)),
};
const TERMINAL: Field = { key: "terminal", label: "terminal", type: "menu", options: FLAG };
const TIME_LIMIT: Field = { key: "time_limit_minutes", label: "time_limit_minutes", type: "number" };
const MAX_VISITS: Field = { key: "max_visits", label: "max_visits", type: "number" };

const FIELDS: Record<Kind, Field[]> = {
  agent: [LABEL, ROLE, WORKSPACE, TIME_LIMIT, MAX_VISITS],
  wait: [LABEL, WAITS_FOR],
  terminal: [LABEL, TERMINAL],
};

function kindOf(frontMatter: Record<string, unknown>): Kind {
  if (frontMatter.terminal === true) return "terminal";
  return typeof frontMatter.waits_for === "string" && frontMatter.waits_for !== "" ? "wait" : "agent";
}

function shown(field: Field, value: unknown): string {
  if (field.type === "menu" && field.key === "terminal") return value === true ? "true" : "false";
  if (typeof value === "string") return value;
  return typeof value === "number" ? String(value) : "";
}

function patchFor(field: Field, raw: string): StationPatch {
  if (field.type === "number") {
    const n = Number(raw);
    return { [field.key]: raw.trim() === "" || !Number.isFinite(n) ? undefined : n };
  }
  if (field.key === "terminal") return { [field.key]: raw === "true" ? true : undefined };
  if (field.type === "menu") return { [field.key]: raw === "" ? undefined : raw };
  return { [field.key]: raw };
}

/** The tools a station may list: the built-in ones and the factory's MCP tools, without `report` and `finish`. */
export const STATION_TOOLS = [
  "Read", "Grep", "Glob", "Edit", "Write", "Bash", "fetch_design", "open_pr", "read_pr", "push_branch", "merge_pr",
  "ask_person", "open_spec_pr", "create_subissue", "list_subissues", "start_subissue", "merge_subissue", "skip_subissue",
  "create_gh_issue", "list_issues",
];
const TOOLS_SHOWN = 6;

function toolsOf(frontMatter: Record<string, unknown>): string[] {
  const raw = frontMatter.tools;
  return Array.isArray(raw) ? raw.filter((t): t is string => typeof t === "string") : [];
}

/** The tools after switching `tool`, kept in the canonical order so switching it back restores the list. */
function toggledTools(current: string[], tool: string): string[] {
  if (current.includes(tool)) return current.filter((t) => t !== tool);
  const rank = (t: string) => {
    const i = STATION_TOOLS.indexOf(t);
    return i < 0 ? STATION_TOOLS.length : i;
  };
  return [...current, tool].sort((a, b) => rank(a) - rank(b));
}

const takenWarning = (taken: string, outcome: string) => `${taken} is already an exit; ${outcome} keeps its name`;

/** The name field of one exit; it renames on blur or Enter, so a name typed on the way to another is never committed. */
function OutcomeName({ outcome, others, onRename, onWarning }: {
  outcome: string;
  others: string[];
  onRename: (to: string) => void;
  onWarning: (message: string | null) => void;
}) {
  const [text, setText] = useState(outcome);
  useEffect(() => setText(outcome), [outcome]);
  const commit = () => {
    const name = text.trim();
    if (name !== outcome && !others.includes(name)) onRename(name);
    setText(outcome);
  };
  return (
    <input
      className="fe-out"
      data-testid={`fe-outcome-${outcome}`}
      value={text}
      size={Math.max(3, text.length)}
      spellCheck={false}
      onChange={(e) => {
        setText(e.target.value);
        const name = e.target.value.trim();
        onWarning(others.includes(name) ? takenWarning(name, outcome) : null);
      }}
      onKeyDown={(e) => {
        if (e.key === "Enter") commit();
      }}
      onBlur={commit}
    />
  );
}

interface FailedRaw {
  text: string;
  error: StationTextError;
}

const rawErrorText = (error: StationTextError) => `Line ${error.line}: ${error.message}`;

function RawEditor({ source, failed, onCommit }: { source: string; failed: FailedRaw | null; onCommit: (text: string) => void }) {
  const [text, setText] = useState(failed?.text ?? source);
  const shownSource = useRef(source);
  useEffect(() => {
    if (shownSource.current === source) return;
    shownSource.current = source;
    setText(source);
  }, [source]);
  return (
    <>
      <textarea
        className="fe-raw"
        data-testid="fe-raw"
        value={text}
        spellCheck={false}
        onChange={(e) => setText(e.target.value)}
        onBlur={() => onCommit(text)}
      />
      {failed && <div className="fe-raw-error" data-testid="fe-raw-error">{rawErrorText(failed.error)}</div>}
    </>
  );
}

interface Props {
  file: StationFile | undefined;
  title: string;
  terminal: boolean;
  /** The names of the other stations an exit may lead to. */
  targets: string[];
  connectOpen: boolean;
  onToggleConnect: () => void;
  allTools: boolean;
  onShowAllTools: () => void;
  onChange: (patch: StationPatch) => void;
  raw: boolean;
  onTab: (raw: boolean) => void;
  /** Applies the edited file text to the draft; returns the error when the text does not parse. */
  onRawCommit: (text: string) => StationTextError | null;
  promptEdit: boolean;
  onPromptEdit: (on: boolean) => void;
  onPromptChange: (prompt: string) => void;
  onClose: () => void;
  onDelete: () => void;
  /** The problems of this station; the ones with a key show under that key's control. */
  problems?: DraftProblem[];
}

function Row({ name, children }: { name: ReactNode; children: ReactNode }) {
  return (
    <div className="fe-row">
      <span className="fe-key">{name}</span>
      <span className="fe-val">{children}</span>
    </div>
  );
}

export function StationEditPanel({ file, title, terminal, targets, connectOpen, onToggleConnect, allTools, onShowAllTools, onChange, raw, onTab, onRawCommit, promptEdit, onPromptEdit, onPromptChange, onClose, onDelete, problems = [] }: Props) {
  const messages = (key: string | undefined) =>
    problems
      .filter((p) => p.key === key && p.label === undefined)
      .map((p, i) => (
        <div key={`${p.rule}-${i}`} className={`fe-row-msg ${p.severity}${key === undefined ? " top" : ""}`} data-testid={`fe-msg-${key ?? "station"}`}>
          {p.message}
        </div>
      ));
  const [nameWarning, setNameWarning] = useState<{ outcome: string; message: string } | null>(null);
  useEffect(() => setNameWarning(null), [file?.path]);
  const source = file ? serializeStation(file) : "";
  // Text that failed to parse outlives the Raw tab, so switching tabs never drops it; a changed file voids it.
  const [failedRaw, setFailedRaw] = useState<(FailedRaw & { path: string; source: string }) | null>(null);
  const failed = failedRaw && failedRaw.path === file?.path && failedRaw.source === source ? failedRaw : null;
  const commitRaw = (text: string) => {
    const error = text === source ? null : onRawCommit(text);
    setFailedRaw(error && file ? { path: file.path, source, text, error } : null);
  };
  const frontMatter = file?.frontMatter ?? {};
  const outcomes = outcomesOf(frontMatter.next);
  const kind = kindOf(frontMatter);
  const tools = toolsOf(frontMatter);
  const listed = allTools ? STATION_TOOLS : STATION_TOOLS.slice(0, TOOLS_SHOWN);
  const visibleTools = [...listed, ...tools.filter((t) => !listed.includes(t))];
  const hiddenCount = STATION_TOOLS.filter((t) => !visibleTools.includes(t)).length;
  const fieldRow = (field: Field) => {
    const value = shown(field, frontMatter[field.key]);
    const id = `fe-${field.key}`;
    return (
      <Fragment key={field.key}>
      <Row name={field.key}>
        {field.type === "menu" ? (
          <select className="fe-select" data-testid={id} value={value} onChange={(e) => onChange(patchFor(field, e.target.value))}>
            {!field.options.some((o) => o.value === value) && <option value={value}>{value}</option>}
            {field.options.map((o) => (
              <option key={o.value} value={o.value}>
                {o.label}
              </option>
            ))}
          </select>
        ) : (
          <input
            className={field.type === "number" ? "fe-input num" : "fe-input"}
            data-testid={id}
            type={field.type}
            value={value}
            placeholder={field.key === "time_limit_minutes" ? "60" : "—"}
            spellCheck={false}
            autoComplete="off"
            onChange={(e) => onChange(patchFor(field, e.target.value))}
          />
        )}
      </Row>
      {messages(field.key)}
      </Fragment>
    );
  };
  const toolRows = (
    <>
      {visibleTools.map((tool) => {
        const on = tools.includes(tool);
        return (
          <Row key={tool} name={`tools.${tool}`}>
            <label className={on ? "fe-check on" : "fe-check"}>
              <input
                type="checkbox"
                className="fe-native"
                data-testid={`fe-tool-${tool}`}
                checked={on}
                onChange={() => {
                  const next = toggledTools(tools, tool);
                  onChange({ tools: next.length === 0 ? undefined : next });
                }}
              />
              <span className="fe-box">{on ? "✓" : ""}</span>
              {on ? "on" : "off"}
            </label>
          </Row>
        );
      })}
      {hiddenCount > 0 && (
        <button type="button" className="fe-link" data-testid="fe-more-tools" onClick={onShowAllTools}>
          {`+ ${hiddenCount} more tools`}
        </button>
      )}
    </>
  );
  const fields = FIELDS[kind];
  const beforeTools = kind === "agent" ? fields.filter((f) => f.key !== "time_limit_minutes" && f.key !== "max_visits") : fields;
  const afterTools = kind === "agent" ? fields.filter((f) => f.key === "time_limit_minutes" || f.key === "max_visits") : [];
  return (
    <div className="panel fe-panel" data-testid="station-panel">
      <div className="panel-head">
        <span className="fe-glyph" aria-hidden="true">{terminal ? "■" : "◆"}</span>
        <span className="panel-name">{cleanText(title)}</span>
        <button type="button" className="panel-close" data-testid="station-panel-close" aria-label="Close panel" onClick={onClose}>
          ✕
        </button>
      </div>
      <div className="fe-path" data-testid="fe-path">{file?.path ?? ""}</div>
      {messages(undefined)}
      <div className="fe-tabs" role="tablist">
        <button type="button" role="tab" aria-selected={!raw} className={raw ? "fe-tab" : "fe-tab on"} data-testid="fe-tab-properties" onClick={() => onTab(false)}>
          Properties
        </button>
        <button type="button" role="tab" aria-selected={raw} className={raw ? "fe-tab on" : "fe-tab"} data-testid="fe-tab-raw" onClick={() => onTab(true)}>
          Raw
        </button>
      </div>
      {file && raw && (
        <div className="fe-scroll">
          <RawEditor source={source} failed={failed} onCommit={commitRaw} />
        </div>
      )}
      {file && !raw && (
        <div className="fe-scroll">
          {failed && (
            <div className="fe-raw-error" data-testid="fe-raw-error">{`Raw text not applied. ${rawErrorText(failed.error)}`}</div>
          )}
          <div className="fe-rows" data-testid="fe-properties">
            {beforeTools.map((field) =>
              field.key === "label" && kind === "agent" ? (
                <Fragment key={field.key}>
                  {fieldRow(field)}
                  <StationStartsOn startsOn={frontMatter.starts_on} problems={problems.filter((p) => p.key === "starts_on")} onChange={onChange} />
                  {messages("starts_on")}
                </Fragment>
              ) : (
                fieldRow(field)
              ),
            )}
            {kind === "agent" && toolRows}
            {afterTools.map(fieldRow)}
            {kind !== "terminal" && (
              <>
                {outcomes.map((o, index) => {
                  const name = o.outcome === "" ? "next" : o.outcome;
                  return (
                    <Fragment key={index}>
                    <Row
                      name={
                        o.outcome === "" ? (
                          "next"
                        ) : (
                          <>
                            {"next."}
                            <OutcomeName
                              outcome={o.outcome}
                              others={outcomes.map((other) => other.outcome).filter((other) => other !== o.outcome)}
                              onRename={(to) => onChange({ next: renameOutcome(frontMatter.next, o.outcome, to) })}
                              onWarning={(message) => setNameWarning(message === null ? null : { outcome: o.outcome, message })}
                            />
                          </>
                        )
                      }
                    >
                      <select
                        className="fe-select"
                        data-testid={`fe-next-${name}`}
                        value={o.target}
                        onChange={(e) => onChange({ next: retargetOutcome(frontMatter.next, o.outcome, e.target.value) })}
                      >
                        {!targets.includes(o.target) && <option value={o.target}>{o.target}</option>}
                        {targets.map((t) => (
                          <option key={t} value={t}>
                            {t}
                          </option>
                        ))}
                      </select>
                      <button
                        type="button"
                        className="fe-x"
                        data-testid={`fe-remove-${name}`}
                        title="Remove"
                        onClick={() => onChange({ next: removeOutcome(frontMatter.next, o.outcome) })}
                      >
                        ×
                      </button>
                    </Row>
                    {nameWarning?.outcome === o.outcome && (
                      <div className="fe-row-msg warning" data-testid={`fe-msg-outcome-${o.outcome}`}>
                        {nameWarning.message}
                      </div>
                    )}
                    </Fragment>
                  );
                })}
                {messages("next")}
                <div className="fe-connect-wrap">
                  <button type="button" className="fe-link" data-testid="fe-connect" onClick={onToggleConnect}>
                    + connect to…
                  </button>
                  {connectOpen && (
                    <div className="fe-menu" data-testid="fe-connect-menu">
                      {targets.map((t) => (
                        <button
                          key={t}
                          type="button"
                          className="fe-menu-item"
                          data-testid={`fe-connect-${t}`}
                          onClick={() => {
                            onChange({ next: connectNext(frontMatter.next, t) });
                            onToggleConnect();
                          }}
                        >
                          {cleanText(t)}
                        </button>
                      ))}
                      <div className="fe-menu-note">Pick where it goes. With a second exit, the exits become named outcomes you can rename.</div>
                    </div>
                  )}
                </div>
              </>
            )}
          </div>
          {kind === "agent" && (
            <div className="fe-prompt-block">
              <div className="fe-prompt-head">
                <span className="fe-key">prompt</span>
                {promptEdit ? (
                  <button type="button" className="fe-link" data-testid="fe-prompt-toggle" onClick={() => onPromptEdit(false)}>
                    Done
                  </button>
                ) : (
                  <button type="button" className="fe-link" data-testid="fe-prompt-edit" onClick={() => onPromptEdit(true)}>
                    Edit
                  </button>
                )}
              </div>
              {promptEdit ? (
                <textarea
                  className="fe-prompt-text"
                  data-testid="fe-prompt-text"
                  value={file.prompt}
                  spellCheck={false}
                  onChange={(e) => onPromptChange(e.target.value)}
                />
              ) : (
                <div className="fe-prompt" data-testid="fe-prompt">
                  <Markdown source={file.prompt} />
                </div>
              )}
            </div>
          )}
        </div>
      )}
      <div className="panel-foot">
        <button type="button" className="panel-edit" data-testid="fe-delete" onClick={onDelete}>
          Delete station
        </button>
      </div>
    </div>
  );
}
