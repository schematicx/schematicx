import { useEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import { Logo, Wordmark } from "./Brand";
import {
  ALLOW_TOOLS,
  DEFAULT_EXPIRY_DAYS,
  EXPIRY_DAYS,
  LEVELS,
  dayText,
  inOrder,
  isOverride,
  sameSet,
  toolsIn,
  untilText,
  type AllowLevel,
} from "../lib/allow";

export const ALLOW_STATES = ["none", "read", "read-some-write", "all-write", "all-write-override", "adding", "custom-expiry", "allowed", "denied", "invalid"] as const;
export type AllowState = (typeof ALLOW_STATES)[number];

interface Start {
  level: AllowLevel | null;
  names: string[];
  advanced: boolean;
  /** The "+ Add" list is open. */
  adding?: boolean;
  /** A custom length in days instead of a preset. */
  customDays?: number;
}

const READ = toolsIn("read");
const WRITE = toolsIn("write");

/** Where each state of the brief starts. */
const STATE_START: Record<AllowState, Start> = {
  none: { level: null, names: [], advanced: false },
  read: { level: "read", names: READ, advanced: false },
  "read-some-write": { level: null, names: [...READ, "retry", "reply"], advanced: true },
  "all-write": { level: "write", names: [...READ, ...WRITE], advanced: false },
  "all-write-override": { level: null, names: [...READ, ...WRITE, "end_work_item"], advanced: true },
  adding: { level: null, names: [...READ, "retry", "reply"], advanced: true, adding: true },
  "custom-expiry": { level: "read", names: READ, advanced: false, customDays: 45 },
  allowed: { level: "write", names: [...READ, ...WRITE], advanced: false },
  denied: { level: null, names: [], advanced: false },
  invalid: { level: null, names: [], advanced: false },
};

const MAX_DAYS = 365;

/** A number-of-days box for a custom length. */
function CustomDays({ days, setDays, setValid, now, focus }: { days: number; setDays: (d: number) => void; setValid: (valid: boolean) => void; now: number; focus: boolean }) {
  const [text, setText] = useState(String(days));
  return (
    <div className="allow-custom">
      <input
        className="token-input allow-custom-input"
        type="number"
        inputMode="numeric"
        min={1}
        max={MAX_DAYS}
        aria-label="Days"
        data-testid="allow-custom-days"
        value={text}
        autoFocus={focus}
        onChange={(e) => {
          setText(e.target.value);
          const n = Number(e.target.value);
          const valid = /^\s*\d+\s*$/.test(e.target.value) && n >= 1 && n <= MAX_DAYS;
          setValid(valid);
          if (valid) setDays(n);
        }}
      />
      <span className="allow-custom-unit">days</span>
      <span className="allow-exp-until">until {untilText(now, days)}</span>
    </div>
  );
}

/** How long the connection lasts: four presets and Custom. */
function Expiry({ days, setDays, setValid, now, startCustom }: { days: number; setDays: (d: number) => void; setValid: (valid: boolean) => void; now: number; startCustom: boolean }) {
  const [custom, setCustom] = useState(startCustom);
  return (
    <div className="allow-exp">
      <div className="allow-section allow-exp-head" id="allow-expiry-label">
        Expires <span className="allow-exp-until">until {untilText(now, days)}</span>
      </div>
      <div className="allow-seg" role="radiogroup" aria-labelledby="allow-expiry-label" data-testid="allow-expiry">
        {EXPIRY_DAYS.map((d) => {
          const on = !custom && d === days;
          return (
            <button
              key={d}
              type="button"
              role="radio"
              aria-checked={on}
              className={`allow-seg-item${on ? " on" : ""}`}
              data-testid={`allow-expiry-${d}`}
              onClick={() => {
                setCustom(false);
                setValid(true);
                setDays(d);
              }}
            >
              {dayText(d)}
            </button>
          );
        })}
        <button type="button" role="radio" aria-checked={custom} className={`allow-seg-item${custom ? " on" : ""}`} data-testid="allow-expiry-custom" onClick={() => setCustom(true)}>
          Custom
        </button>
      </div>
      {custom && <CustomDays days={days} setDays={setDays} setValid={setValid} now={now} focus={!startCustom} />}
    </div>
  );
}

export interface AllowCardProps {
  state?: AllowState;
  /** The app's own name for itself, as it sends it. */
  app: string;
  /** Where the browser goes back to after the answer. */
  redirect: string;
  defaultName: string;
  /** The time the request is shown, for the expiry date. */
  now: number;
  /** Resolves whether the answer was taken; the end page shows only then. Without it every answer is taken. */
  onAnswer?: ((answer: AllowAnswer) => Promise<boolean>) | undefined;
}

/** What the owner chose: a refusal, or the connection's name, tools and days. */
export type AllowAnswer = { allow: false } | { allow: true; name: string; tools: string[]; days: number };

function Shell({ children, narrow }: { children: ReactNode; narrow?: boolean }) {
  return (
    <div className={`token-card allow-card${narrow ? " allow-narrow" : ""}`} data-testid="allow-card">
      <div className="token-brand allow-brand">
        <Logo />
        <div className="token-title">
          <Wordmark />
        </div>
      </div>
      {children}
    </div>
  );
}

function Chip({ name, onRemove }: { name: string; onRemove: () => void }) {
  return (
    <span className="allow-chip" data-testid={`allow-chip-${name}`}>
      {name}
      <button type="button" className="allow-chip-x" aria-label={`Remove ${name}`} onClick={onRemove}>
        ×
      </button>
    </span>
  );
}

function AddMenu({ names, onAdd, onClose }: { names: string[]; onAdd: (name: string) => void; onClose: () => void }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const away = (e: MouseEvent) => {
      if (ref.current && !(e.target instanceof Node && ref.current.parentElement?.contains(e.target))) onClose();
    };
    const esc = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    document.addEventListener("mousedown", away);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("mousedown", away);
      document.removeEventListener("keydown", esc);
    };
  }, [onClose]);
  const rest = ALLOW_TOOLS.filter((t) => !names.includes(t.name));
  const groups: [string, string][] = [
    ["read", "Read"],
    ["write", "Write"],
    ["override", "Overrides"],
  ];
  return (
    <div className="allow-menu" ref={ref} role="listbox" aria-label="Add permission" data-testid="allow-add-menu">
      {rest.length === 0 && <div className="allow-menu-empty">Every permission is already in.</div>}
      {groups.map(([g, label]) => {
        const items = rest.filter((t) => t.group === g);
        if (items.length === 0) return null;
        return (
          <div key={g}>
            <div className={`allow-menu-label${g === "override" ? " ov" : ""}`}>{label}</div>
            {items.map((t) => (
              <button key={t.name} type="button" role="option" aria-selected="false" className="allow-menu-item" onClick={() => onAdd(t.name)}>
                <span className="allow-menu-name">{t.name}</span>
                <span className="allow-menu-what">
                  {t.what} {t.only && <span className="allow-cond">{t.only}</span>}
                </span>
              </button>
            ))}
          </div>
        );
      })}
    </div>
  );
}

/** The page Claude Code opens in the browser to ask for a connection: the token card's sibling. */
export function AllowCard({ state = "none", app, redirect, defaultName, now, onAnswer }: AllowCardProps) {
  const start = STATE_START[state];
  const [level, setLevel] = useState<AllowLevel | null>(start.level);
  const [names, setNames] = useState<string[]>(start.names);
  const [advanced, setAdvanced] = useState(start.advanced);
  const [adding, setAdding] = useState(start.adding ?? false);
  const [name, setName] = useState(defaultName);
  const [days, setDays] = useState<number>(start.customDays ?? DEFAULT_EXPIRY_DAYS);
  const [daysValid, setDaysValid] = useState(true);
  const [answer, setAnswer] = useState<AllowAnswer | null>(state === "allowed" ? { allow: true, name, tools: names, days } : state === "denied" ? { allow: false } : null);
  const [sending, setSending] = useState(false);

  if (state === "invalid") {
    return (
      <Shell narrow>
        <div className="allow-result" data-testid="allow-invalid">
          <h1 className="allow-heading">This request can't be used</h1>
          <p className="allow-text">It has expired or was already answered. Nothing was connected.</p>
          <p className="allow-close">Start again from {app}.</p>
        </div>
      </Shell>
    );
  }

  if (answer) {
    const allowed = answer.allow;
    const tools = answer.allow ? answer.tools : [];
    const nOv = tools.filter(isOverride).length;
    return (
      <Shell narrow>
        <div className="allow-result" data-testid={allowed ? "allow-allowed" : "allow-denied"}>
          <span className={`allow-mark ${allowed ? "ok" : "no"}`} aria-hidden="true">
            {allowed ? "✓" : "–"}
          </span>
          <h1 className="allow-heading">{allowed ? `${app} is connected` : `${app} was not connected`}</h1>
          <p className="allow-text">
            {allowed ? (
              <>
                As <strong>{answer.name}</strong>, with {tools.length} {tools.length === 1 ? "permission" : "permissions"}
                {nOv > 0 && ` (${nOv} ${nOv === 1 ? "override" : "overrides"})`}, until {untilText(now, answer.days)}.
              </>
            ) : (
              "It can't see or change anything in this factory."
            )}
          </p>
          <p className="allow-close">You can close this tab.</p>
        </div>
      </Shell>
    );
  }

  const levelInfo = LEVELS.find((l) => l.key === level);

  const pick = (key: AllowLevel) => {
    setLevel(key);
    setNames(LEVELS.find((l) => l.key === key)!.tools);
  };
  // Editing the permissions by hand leaves the levels behind, unless the result is exactly one of them.
  const edit = (next: string[]) => {
    setNames(next);
    setLevel(LEVELS.find((l) => sameSet(next, l.tools))?.key ?? null);
  };
  const remove = (n: string) => edit(names.filter((x) => x !== n));
  const add = (n: string) => edit(inOrder([...names, n]));

  const allowLabel = names.length === 0 ? "Allow" : levelInfo ? `Allow ${levelInfo.title.toLowerCase()}` : `Allow ${names.length} ${names.length === 1 ? "permission" : "permissions"}`;
  // The confirmation shows the answer as sent, since the controls stay editable while it is in flight.
  const answerWith = async (a: AllowAnswer) => {
    setSending(true);
    const taken = onAnswer ? await onAnswer(a) : true;
    setSending(false);
    if (taken) setAnswer(a);
  };

  return (
    <Shell>
      <div className="allow-ask">
        <h1 className="allow-heading big">Authorize {app}</h1>
        <p className="allow-lead">Grant access to this factory</p>
        <p className="allow-sub">
          Redirects to <code className="token-cmd">{redirect}</code>
        </p>
      </div>

      <label className="allow-label" htmlFor="allow-name">
        Name
      </label>
      <input id="allow-name" className="token-input allow-input" data-testid="allow-name" value={name} spellCheck={false} onChange={(e) => setName(e.target.value)} />
      <p className="allow-hint">Shown in work item history next to everything it does.</p>

      <div className="allow-section" id="allow-level-label">
        Access level
      </div>
      <div className="allow-levels" role="radiogroup" aria-labelledby="allow-level-label">
        {LEVELS.map((l) => {
          const on = l.key === level;
          return (
            <button
              key={l.key}
              type="button"
              role="radio"
              aria-checked={on}
              className={`allow-level${on ? " on" : ""}${l.key === "full" ? " full" : ""}`}
              data-testid={`allow-level-${l.key}`}
              onClick={() => pick(l.key)}
            >
              <span className="allow-radio" aria-hidden="true" />
              <span className="allow-level-text">
                <span className="allow-level-title">{l.title}</span>
                <span className="allow-level-what">{l.what}</span>
              </span>
            </button>
          );
        })}
      </div>

      <div className={`allow-adv${advanced ? " open" : ""}`}>
        <button type="button" className="allow-adv-toggle" aria-expanded={advanced} data-testid="allow-advanced" onClick={() => setAdvanced((a) => !a)}>
          <span className="allow-adv-text">
            <span className="allow-adv-title">Advanced</span>
            <span className="allow-adv-sub">Add or remove single permissions.</span>
          </span>
          <span className="allow-count">{names.length} of {ALLOW_TOOLS.length}</span>
          <span className={`allow-chev${advanced ? " open" : ""}`} aria-hidden="true">
            ›
          </span>
        </button>

        {advanced && (
          <div className="allow-adv-body">
            <div className="allow-field" data-testid="allow-field">
              {names.map((n) => (
                <Chip key={n} name={n} onRemove={() => remove(n)} />
              ))}
              <button type="button" className={`allow-add${adding ? " on" : ""}`} data-testid="allow-add" onClick={() => setAdding((a) => !a)}>
                + Add
              </button>
              {adding && <AddMenu names={names} onAdd={add} onClose={() => setAdding(false)} />}
            </div>
            {names.length === 0 && <p className="allow-hint">Nothing in yet. Pick a level or add a permission.</p>}
          </div>
        )}
      </div>

      <Expiry days={days} setDays={setDays} setValid={setDaysValid} now={now} startCustom={start.customDays !== undefined} />

      <div className="allow-buttons">
        <button type="button" className="allow-deny" data-testid="allow-deny" disabled={sending} onClick={() => void answerWith({ allow: false })}>
          Deny
        </button>
        <button type="button" className="token-continue allow-allow" data-testid="allow-allow" disabled={names.length === 0 || !daysValid || sending} onClick={() => void answerWith({ allow: true, name, tools: names, days })}>
          {allowLabel}
        </button>
      </div>
      {names.length === 0 && <p className="allow-hint allow-center">Pick an access level to allow.</p>}
    </Shell>
  );
}
