import { Fragment, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { connectNext, draftTitle, outcomesOf, removeOutcome, renameOutcome, retargetOutcome } from "../lib/draftMap";
import { isWaitStation } from "../lib/draftProblems";
import type { ShownProblem } from "../lib/dryRun";
import type { StationFileWire } from "../types";
import { Chips, StationStartsOn, type StationPatch } from "./StationStartsOn";

/**
 * The tools a station may list: claude's writing tools, then the engine's tools of internal/run. Never the reading
 * tools every agent has, nor report and finish, which every agent is given.
 */
export const STATION_TOOLS = [
  "Edit",
  "Write",
  "Bash",
  "fetch_design",
  "open_pr",
  "push_branch",
  "read_pr",
  "merge_pr",
  "ask_person",
  "create_issue",
  "list_issues",
  "create_subissue",
  "list_subissues",
  "start_subissue",
  "merge_subissue",
  "skip_subissue",
];
const TOOLS_SHOWN = 6;
const WAITS_FOR = ["pr_merged", "person_approval", "person_reply"];
const CONTEXTS = ["fresh", "resume"];
const PROVIDERS = ["claude", "codex"];
/** The time limit of one run when the station sets none. */
const DEFAULT_TIME_LIMIT = "1h";
// How far below the panel's top the exits sit while the connect menu is open, so the menu fits under them.
const CONNECT_SCROLL_TOP = 40;
const CONNECT_NOTE = "Pick where it goes. With a second exit, the exits become named outcomes you can rename.";
const TAKEN = (taken: string, outcome: string) => `${taken} is already an exit; ${outcome} keeps its name`;

/** What the panel shows besides the file: its Raw tab, the prompt as text, every tool, the connect menu. */
export interface PanelView {
  raw: boolean;
  promptEdit: boolean;
  allTools: boolean;
  connect: boolean;
}

export interface StationEditPanelProps {
  file: StationFileWire;
  view: PanelView;
  /** The stations an exit may lead to, `end` included, the station itself not. */
  targets: string[];
  /** The agent stations it may spawn, itself not among them. */
  spawnTargets: string[];
  /** The factory's model, shown when the station sets none. */
  factoryModel: string | undefined;
  /** The station's problems; one with a key shows under that key's field. */
  problems: ShownProblem[];
  onView: (view: Partial<PanelView>) => void;
  onChange: (patch: StationPatch) => void;
  onPrompt: (prompt: string) => void;
  onRaw: (text: string) => void;
  onDelete: () => void;
  onClose: () => void;
}

const stringOf = (value: unknown): string => (typeof value === "string" ? value : typeof value === "number" ? String(value) : "");

const listOf = (value: unknown): string[] => (Array.isArray(value) ? value.filter((t): t is string => typeof t === "string") : []);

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

function Row({ name, children }: { name: ReactNode; children: ReactNode }) {
  return (
    <div className="fe-row">
      <span className="fe-key">{name}</span>
      <span className="fe-val">{children}</span>
    </div>
  );
}

function Menu({ id, value, options, empty, onChange }: { id: string; value: string; options: string[]; empty?: string; onChange: (value: string) => void }) {
  return (
    <select className="fe-select" data-testid={id} value={value} onChange={(e) => onChange(e.target.value)}>
      {empty !== undefined && <option value="">{empty}</option>}
      {value !== "" && !options.includes(value) && <option value={value}>{value}</option>}
      {options.map((o) => (
        <option key={o} value={o}>
          {o}
        </option>
      ))}
    </select>
  );
}

function Field({ id, value, placeholder, num, onChange }: { id: string; value: string; placeholder: string; num?: boolean; onChange: (value: string) => void }) {
  return (
    <input
      className={num ? "fe-input num" : "fe-input"}
      data-testid={id}
      value={value}
      placeholder={placeholder}
      spellCheck={false}
      autoComplete="off"
      onChange={(e) => onChange(e.target.value)}
    />
  );
}

/** The tools after switching `tool`, in STATION_TOOLS order, so switching it back restores the list. */
function toggled(tools: string[], tool: string): string[] {
  if (tools.includes(tool)) return tools.filter((t) => t !== tool);
  const rank = (t: string) => (STATION_TOOLS.includes(t) ? STATION_TOOLS.indexOf(t) : STATION_TOOLS.length);
  return [...tools, tool].sort((a, b) => rank(a) - rank(b));
}

function ToolRows({ tools, all, onChange, onShowAll }: { tools: string[]; all: boolean; onChange: (tools: string[]) => void; onShowAll: () => void }) {
  const listed = all ? STATION_TOOLS : STATION_TOOLS.slice(0, TOOLS_SHOWN);
  const shown = [...listed, ...STATION_TOOLS.filter((t) => tools.includes(t) && !listed.includes(t))];
  const hidden = STATION_TOOLS.length - shown.length;
  return (
    <>
      {shown.map((tool) => {
        const on = tools.includes(tool);
        return (
          <Row key={tool} name={`tools.${tool}`}>
            <label className={on ? "fe-check on" : "fe-check"}>
              <input type="checkbox" className="fe-native" data-testid={`fe-tool-${tool}`} checked={on} onChange={() => onChange(toggled(tools, tool))} />
              <span className="fe-box">{on ? "✓" : ""}</span>
              {on ? "on" : "off"}
            </label>
          </Row>
        );
      })}
      {hidden > 0 && (
        <button type="button" className="fe-link" data-testid="fe-more-tools" onClick={onShowAll}>
          {`+ ${hidden} more tools`}
        </button>
      )}
    </>
  );
}

/** The name field of one outcome; it renames on blur or Enter, so a name typed on the way to another is never committed. */
function OutcomeName({ outcome, others, onRename, onWarning }: { outcome: string; others: string[]; onRename: (to: string) => void; onWarning: (message: string | null) => void }) {
  const [text, setText] = useState(outcome);
  useEffect(() => setText(outcome), [outcome]);
  const commit = () => {
    const name = text.trim();
    if (name !== outcome && !others.includes(name)) onRename(name);
    setText(outcome);
    onWarning(null);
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
        onWarning(others.includes(name) ? TAKEN(name, outcome) : null);
      }}
      onKeyDown={(e) => {
        if (e.key === "Enter") commit();
      }}
      onBlur={commit}
    />
  );
}

function NextRows({ next, targets, connect, onNext, onConnect }: { next: unknown; targets: string[]; connect: boolean; onNext: (next: unknown) => void; onConnect: (open: boolean) => void }) {
  const exits = outcomesOf(next);
  const [warning, setWarning] = useState<{ outcome: string; message: string } | null>(null);
  return (
    <>
      {exits.map(({ outcome, target }) => {
        const name = outcome || "next";
        const label = outcome ? (
          <>
            {"next."}
            <OutcomeName
              outcome={outcome}
              others={exits.map((e) => e.outcome).filter((o) => o !== outcome)}
              onRename={(to) => onNext(renameOutcome(next, outcome, to))}
              onWarning={(message) => setWarning(message === null ? null : { outcome, message })}
            />
          </>
        ) : (
          "next"
        );
        return (
          <Fragment key={name}>
            <Row name={label}>
              <select className="fe-select" data-testid={`fe-next-${name}`} value={target} onChange={(e) => onNext(retargetOutcome(next, outcome, e.target.value))}>
                {!targets.includes(target) && <option value={target}>{target}</option>}
                {targets.map((t) => (
                  <option key={t} value={t}>
                    {t}
                  </option>
                ))}
              </select>
              <button type="button" className="fe-x" data-testid={`fe-remove-${name}`} title="Remove" onClick={() => onNext(removeOutcome(next, outcome))}>
                ×
              </button>
            </Row>
            {warning?.outcome === outcome && (
              <div className="fe-row-msg warning" data-testid={`fe-msg-outcome-${outcome}`}>
                {warning.message}
              </div>
            )}
          </Fragment>
        );
      })}
      <div className="fe-connect-wrap">
        <button type="button" className="fe-link" data-testid="fe-connect" onClick={() => onConnect(!connect)}>
          + connect to…
        </button>
        {connect && (
          <div className="fe-menu" data-testid="fe-connect-menu">
            {targets.map((t) => (
              <button
                key={t}
                type="button"
                className="fe-menu-item"
                data-testid={`fe-connect-${t}`}
                onClick={() => {
                  onNext(connectNext(next, t));
                  onConnect(false);
                }}
              >
                {t}
              </button>
            ))}
            <div className="fe-menu-note">{CONNECT_NOTE}</div>
          </div>
        )}
      </div>
    </>
  );
}

const underKey = (p: ShownProblem, key: string) => p.key === key || p.key?.startsWith(`${key}.`) === true;

/**
 * The station panel in edit mode. Properties holds the keys of docs/definition.md and the prompt; a wait station shows
 * only waits_for and next. Raw holds the file's whole text.
 */
export function StationEditPanel({ file, view, targets, spawnTargets, factoryModel, problems, onView, onChange, onPrompt, onRaw, onDelete, onClose }: StationEditPanelProps) {
  const { raw, promptEdit, allTools, connect } = view;
  const wait = isWaitStation(file);
  const fm = file.frontMatter;
  const messages = (key: string) =>
    problems
      .filter((p) => underKey(p, key) && p.label === undefined)
      .map((p, i) => (
        <div key={i} className="fe-row-msg error" data-testid={`fe-msg-${key}`}>
          {p.message}
        </div>
      ));
  const set = (key: string) => (value: string) => onChange({ [key]: value.trim() === "" ? undefined : value });
  const scroll = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const place = () => {
      const box = scroll.current;
      const exits = box?.querySelector<HTMLElement>('[data-testid^="fe-next-"]');
      if (!connect || !box || !exits) return;
      box.scrollTop = exits.getBoundingClientRect().top - box.getBoundingClientRect().top + box.scrollTop - CONNECT_SCROLL_TOP;
    };
    place();
    // Rows are shorter until the fonts load, which would leave the panel scrolled short of where it belongs.
    void document.fonts?.ready.then(place);
  }, [connect]);
  const spawns = listOf(fm.spawns);
  const maxVisits = (value: string) => {
    const n = Number(value);
    onChange({ max_visits: value.trim() === "" ? undefined : Number.isInteger(n) ? n : value });
  };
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
        <button type="button" aria-pressed={!raw} className={raw ? "fe-tab" : "fe-tab on"} data-testid="fe-tab-properties" onClick={() => onView({ raw: false })}>
          Properties
        </button>
        <button type="button" aria-pressed={raw} className={raw ? "fe-tab on" : "fe-tab"} data-testid="fe-tab-raw" onClick={() => onView({ raw: true })}>
          Raw
        </button>
      </div>
      <div className="fe-scroll" ref={scroll}>
        {raw ? (
          <textarea className="fe-raw" data-testid="fe-raw" value={file.raw} spellCheck={false} onChange={(e) => onRaw(e.target.value)} />
        ) : (
          <>
            <div className="fe-rows" data-testid="fe-properties">
              {!wait && <StationStartsOn startsOn={fm.starts_on} problems={problems.filter((p) => underKey(p, "starts_on"))} onChange={onChange} />}
              {messages("starts_on")}
              {!wait && (
                <ToolRows tools={listOf(fm.tools)} all={allTools} onChange={(tools) => onChange({ tools: tools.length === 0 ? undefined : tools })} onShowAll={() => onView({ allTools: true })} />
              )}
              {messages("tools")}
              <NextRows next={fm.next} targets={targets} connect={connect} onNext={(next) => onChange({ next })} onConnect={(open) => onView({ connect: open })} />
              {messages("next")}
              <Row name="waits_for">
                <Menu id="fe-waits-for" value={stringOf(fm.waits_for)} options={WAITS_FOR} empty={wait ? undefined : "—"} onChange={set("waits_for")} />
              </Row>
              {messages("waits_for")}
              {wait && (
                <>
                  {messages("spawns")}
                  {messages("model")}
                  {messages("provider")}
                </>
              )}
              {!wait && (
                <>
                  <Row name="spawns">
                    <Chips
                      id="fe-spawns"
                      items={spawns}
                      add="+ station"
                      allowed={spawnTargets}
                      onChange={(names) => onChange({ spawns: names.length === 0 ? undefined : names })}
                    />
                  </Row>
                  {spawnTargets.length === 0 && <div className="fe-tnote none">No other station to spawn.</div>}
                  {messages("spawns")}
                  <Row name="context">
                    <Menu id="fe-context" value={stringOf(fm.context) || "fresh"} options={CONTEXTS} onChange={(v) => onChange({ context: v === "fresh" ? undefined : v })} />
                  </Row>
                  <Row name="provider">
                    <Menu id="fe-provider" value={stringOf(fm.provider) || "claude"} options={PROVIDERS} onChange={(v) => onChange({ provider: v === "claude" ? undefined : v })} />
                  </Row>
                  {messages("provider")}
                  <Row name="model">
                    <Field id="fe-model" value={stringOf(fm.model)} placeholder={factoryModel ?? "—"} onChange={set("model")} />
                  </Row>
                  {messages("model")}
                  <Row name="time_limit">
                    <Field id="fe-time-limit" value={stringOf(fm.time_limit)} placeholder={DEFAULT_TIME_LIMIT} num onChange={set("time_limit")} />
                  </Row>
                  {messages("time_limit")}
                  <Row name="max_visits">
                    <Field id="fe-max-visits" value={stringOf(fm.max_visits)} placeholder="—" num onChange={maxVisits} />
                  </Row>
                  {messages("max_visits")}
                </>
              )}
            </div>
            {!wait && (
              <div className="fe-prompt-block">
                <div className="fe-prompt-head">
                  <span className="fe-key">prompt</span>
                  {promptEdit ? (
                    <button type="button" className="fe-link" data-testid="fe-prompt-done" onClick={() => onView({ promptEdit: false })}>
                      Done
                    </button>
                  ) : (
                    <button type="button" className="fe-link" data-testid="fe-prompt-edit" onClick={() => onView({ promptEdit: true })}>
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
            )}
          </>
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
