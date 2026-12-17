import { Fragment, useLayoutEffect, useRef, type ReactNode } from 'react';
import {
  CONTEXTS, PROVIDERS, STATION_TOOLS, TOOLS_SHOWN, WAITS_FOR, stationPath,
  type EditProblem, type StartsOn, type StationFile,
} from '../data/definition';
import { exitsOf, isWait, stationText, titleOf } from '../lib/stationFile';

/** The default time limit of one run, shown when the station sets none. */
const DEFAULT_TIME_LIMIT = '1h';
// How far below the panel's top the exits sit while the connect menu is open, so the menu fits under them.
const CONNECT_SCROLL_TOP = 40;
const CONNECT_NOTE = 'Pick where it goes. With a second exit, the exits become named outcomes you can rename.';

function Row({ name, children }: { name: ReactNode; children: ReactNode }) {
  return (
    <div className="fe-row">
      <span className="fe-key">{name}</span>
      <span className="fe-val">{children}</span>
    </div>
  );
}

function Menu({ id, value, options, empty }: { id: string; value: string; options: readonly string[]; empty?: string }) {
  return (
    <select className="fe-select" data-testid={id} value={value} onChange={() => undefined}>
      {empty !== undefined && <option value="">{empty}</option>}
      {options.map((o) => <option key={o} value={o}>{o}</option>)}
    </select>
  );
}

function Field({ id, value, placeholder, num }: { id: string; value: string; placeholder: string; num?: boolean }) {
  return (
    <input
      className={num ? 'fe-input num' : 'fe-input'}
      data-testid={id}
      value={value}
      placeholder={placeholder}
      spellCheck={false}
      autoComplete="off"
      onChange={() => undefined}
    />
  );
}

function Switch({ id, on, label }: { id: string; on: boolean; label: string }) {
  return (
    <label className={on ? 'fe-switch on' : 'fe-switch'}>
      <input type="checkbox" className="fe-native" data-testid={id} checked={on} onChange={() => undefined} />
      <span className="fe-switch-track" />
      {label}
    </label>
  );
}

/** A list of names as removable chips, then a field that adds one. */
function Chips({ id, items, add }: { id: string; items: string[]; add: string }) {
  return (
    <span className="fe-chips" data-testid={id}>
      {items.map((item) => (
        <span key={item} className="fe-chip" data-testid={`${id}-${item}`}>
          {item}
          <button type="button" className="fe-chip-x" data-testid={`${id}-remove-${item}`} title="Remove">×</button>
        </span>
      ))}
      <input className="fe-chip-add" data-testid={`${id}-add`} placeholder={add} size={8} spellCheck={false} autoComplete="off" />
    </span>
  );
}

/** One label field, a schedule field with its repos, and the manual switch: the three ways work starts here. */
function StartsOnFields({ startsOn, problems }: { startsOn: StartsOn; problems: EditProblem[] }) {
  const labelProblems = problems.filter((p) => p.label !== undefined);
  return (
    <div className="fe-starts" data-testid="fe-starts-on">
      <div className="fe-key">starts_on</div>
      <Row name="label">
        <Field id="fe-starts-label" value={startsOn.label ?? ''} placeholder="—" />
      </Row>
      {labelProblems.map((p) => (
        <div key={p.label} className="fe-trig-msg error" data-testid={`fe-msg-label-${p.label}`}>{p.message}</div>
      ))}
      <Row name="schedule">
        <Field id="fe-starts-schedule" value={startsOn.schedule ?? ''} placeholder="cron or @daily" />
      </Row>
      <Row name="repos">
        <Chips id="fe-starts-repos" items={startsOn.repos ?? []} add="+ repo" />
      </Row>
      {!startsOn.repos?.length && <div className="fe-tnote none">Every repo, when there is a schedule.</div>}
      <Row name="manual">
        <Switch id="fe-starts-manual" on={startsOn.manual === true} label="Run on the page" />
      </Row>
    </div>
  );
}

function ToolRows({ tools, all }: { tools: string[]; all: boolean }) {
  const listed = all ? STATION_TOOLS : STATION_TOOLS.slice(0, TOOLS_SHOWN);
  const shown = [...listed, ...STATION_TOOLS.filter((t) => tools.includes(t) && !listed.includes(t))];
  const hidden = STATION_TOOLS.length - shown.length;
  return (
    <>
      {shown.map((tool) => {
        const on = tools.includes(tool);
        return (
          <Row key={tool} name={`tools.${tool}`}>
            <label className={on ? 'fe-check on' : 'fe-check'}>
              <input type="checkbox" className="fe-native" data-testid={`fe-tool-${tool}`} checked={on} onChange={() => undefined} />
              <span className="fe-box">{on ? '✓' : ''}</span>
              {on ? 'on' : 'off'}
            </label>
          </Row>
        );
      })}
      {hidden > 0 && <button type="button" className="fe-link" data-testid="fe-more-tools">{`+ ${hidden} more tools`}</button>}
    </>
  );
}

function NextRows({ station, targets, connect }: { station: StationFile; targets: string[]; connect: boolean }) {
  const exits = exitsOf(station.next);
  return (
    <>
      {exits.map(({ outcome, target }) => {
        const name = outcome || 'next';
        return (
          <Row
            key={name}
            name={outcome ? <>{'next.'}<input className="fe-out" data-testid={`fe-outcome-${outcome}`} value={outcome} size={Math.max(3, outcome.length)} spellCheck={false} onChange={() => undefined} /></> : 'next'}
          >
            <select className="fe-select" data-testid={`fe-next-${name}`} value={target} onChange={() => undefined}>
              {!targets.includes(target) && <option value={target}>{target}</option>}
              {targets.map((t) => <option key={t} value={t}>{t}</option>)}
            </select>
            <button type="button" className="fe-x" data-testid={`fe-remove-${name}`} title="Remove">×</button>
          </Row>
        );
      })}
      <div className="fe-connect-wrap">
        <button type="button" className="fe-link" data-testid="fe-connect">+ connect to…</button>
        {connect && (
          <div className="fe-menu" data-testid="fe-connect-menu">
            {targets.map((t) => (
              <button key={t} type="button" className="fe-menu-item" data-testid={`fe-connect-${t}`}>{t}</button>
            ))}
            <div className="fe-menu-note">{CONNECT_NOTE}</div>
          </div>
        )}
      </div>
    </>
  );
}

function Prompt({ text }: { text: string }) {
  const inline = (line: string) => line.split(/(`[^`]+`)/).map((part, i) =>
    part.startsWith('`') && part.endsWith('`') ? <code key={i}>{part.slice(1, -1)}</code> : <Fragment key={i}>{part}</Fragment>);
  const blocks = text.split(/\n\n+/);
  return (
    <div className="fe-prompt" data-testid="fe-prompt">
      {blocks.map((block, i) => {
        if (/^#+ /.test(block)) return <div key={i} className="md-h">{block.replace(/^#+ /, '')}</div>;
        if (block.startsWith('- ')) return <ul key={i}>{block.split('\n').map((l, j) => <li key={j}>{inline(l.slice(2))}</li>)}</ul>;
        return <p key={i}>{inline(block)}</p>;
      })}
      {text === '' && <p className="fe-tnote">No prompt yet.</p>}
    </div>
  );
}

export interface StationEditPanelProps {
  factory: string;
  station: StationFile;
  /** The stations an exit or a spawn may lead to, `end` included. */
  targets: string[];
  /** The factory's model, shown when the station sets none. */
  factoryModel: string;
  problems: EditProblem[];
  raw: boolean;
  promptEdit: boolean;
  allTools: boolean;
  connect: boolean;
  closeHref: string;
}

/** The station panel in edit mode: Properties in the keys of docs/definition.md, or the file's Raw text. */
export function StationEditPanel({ factory, station, targets, factoryModel, problems, raw, promptEdit, allTools, connect, closeHref }: StationEditPanelProps) {
  const wait = isWait(station);
  const messages = (key: string) => problems.filter((p) => p.key === key && p.label === undefined).map((p, i) => (
    <div key={i} className="fe-row-msg error" data-testid={`fe-msg-${key}`}>{p.message}</div>
  ));
  const spawnTargets = targets.filter((t) => t !== 'end');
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
    void document.fonts.ready.then(place);
  }, [connect]);
  return (
    <div className="panel fe-panel" data-testid="station-panel">
      <div className="panel-head">
        <span className="fe-glyph" aria-hidden="true">◆</span>
        <span className="panel-name">{titleOf(station.name)}</span>
        <span className="panel-count">{wait ? 'wait station' : 'agent station'}</span>
        <button type="button" className="panel-close" data-testid="station-panel-close" aria-label="Close panel" onClick={() => { window.location.hash = closeHref; }}>
          ✕
        </button>
      </div>
      <div className="fe-path" data-testid="fe-path">{stationPath(factory, station.name)}</div>
      <div className="fe-tabs">
        <button type="button" aria-pressed={!raw} className={raw ? 'fe-tab' : 'fe-tab on'} data-testid="fe-tab-properties">Properties</button>
        <button type="button" aria-pressed={raw} className={raw ? 'fe-tab on' : 'fe-tab'} data-testid="fe-tab-raw">Raw</button>
      </div>
      <div className="fe-scroll" ref={scroll}>
        {raw ? (
          <textarea className="fe-raw" data-testid="fe-raw" value={stationText(station)} spellCheck={false} onChange={() => undefined} />
        ) : (
          <>
            <div className="fe-rows" data-testid="fe-properties">
              {!wait && <StartsOnFields startsOn={station.startsOn ?? {}} problems={problems.filter((p) => p.key === 'starts_on')} />}
              {messages('starts_on')}
              {!wait && <ToolRows tools={station.tools ?? []} all={allTools} />}
              {messages('tools')}
              <NextRows station={station} targets={targets} connect={connect} />
              {messages('next')}
              <Row name="waits_for"><Menu id="fe-waits-for" value={station.waitsFor ?? ''} options={WAITS_FOR} empty={wait ? undefined : '—'} /></Row>
              {!wait && (
                <>
                  <Row name="spawns"><Chips id="fe-spawns" items={station.spawns ?? []} add="+ station" /></Row>
                  {spawnTargets.length === 0 && <div className="fe-tnote none">No other station to spawn.</div>}
                  <Row name="context"><Menu id="fe-context" value={station.context ?? 'fresh'} options={CONTEXTS} /></Row>
                  <Row name="provider"><Menu id="fe-provider" value={station.provider ?? 'claude'} options={PROVIDERS} /></Row>
                  <Row name="model"><Field id="fe-model" value={station.model ?? ''} placeholder={factoryModel} /></Row>
                  <Row name="time_limit"><Field id="fe-time-limit" value={station.timeLimit ?? ''} placeholder={DEFAULT_TIME_LIMIT} num /></Row>
                  <Row name="max_visits"><Field id="fe-max-visits" value={station.maxVisits === undefined ? '' : String(station.maxVisits)} placeholder="—" num /></Row>
                </>
              )}
            </div>
            {!wait && (
              <div className="fe-prompt-block">
                <div className="fe-prompt-head">
                  <span className="fe-key">prompt</span>
                  {promptEdit
                    ? <button type="button" className="fe-link" data-testid="fe-prompt-done">Done</button>
                    : <button type="button" className="fe-link" data-testid="fe-prompt-edit">Edit</button>}
                </div>
                {promptEdit
                  ? <textarea className="fe-prompt-text" data-testid="fe-prompt-text" value={station.prompt} spellCheck={false} onChange={() => undefined} />
                  : <Prompt text={station.prompt ?? ''} />}
              </div>
            )}
          </>
        )}
      </div>
      <div className="panel-foot">
        <button type="button" className="panel-edit" data-testid="fe-delete">Delete station</button>
      </div>
    </div>
  );
}
