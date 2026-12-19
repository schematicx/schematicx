import { useState } from "react";
import { factoryKey, pendingIcon } from "../lib/factories";
import { checkName, createFactory, engineRefusal, pullRequestLabel, TEMPLATE_NAMES, TEMPLATES, type CreatedFactory, type Refusal, type TemplateName } from "../lib/newFactory";
import { TopBar } from "./TopBar";

interface Props {
  fetcher?: typeof fetch;
  existing: string[];
  onCreated?: (key: string) => void;
}

function Chain({ stations }: { stations: string[] }) {
  return (
    <span className="tpl-chain">
      {stations.map((station, i) => (
        <span key={station} className="tpl-step">
          {i > 0 && <span className="tpl-arrow" />}
          <span className={station === "done" ? "tpl-station terminal" : "tpl-station"}>{station}</span>
        </span>
      ))}
    </span>
  );
}

export function NewFactoryPage({ fetcher, existing, onCreated }: Props) {
  const [template, setTemplate] = useState<TemplateName>("core");
  const [edited, setEdited] = useState<string | null>(null);
  const [sending, setSending] = useState(false);
  const [failed, setFailed] = useState(false);
  const [refusal, setRefusal] = useState<Refusal | null>(null);
  const [created, setCreated] = useState<CreatedFactory | null>(null);
  const name = edited ?? template;
  const key = factoryKey(name);
  const icon = pendingIcon(name);
  const letter = icon.letter === "" ? "?" : icon.letter;

  const chooseTemplate = (key: TemplateName) => {
    setTemplate(key);
    if (edited === null && key !== template) setRefusal(null);
  };

  const submit = async () => {
    setFailed(false);
    const caught = checkName(name, key, existing);
    setRefusal(caught);
    if (caught) return;
    setSending(true);
    const result = await createFactory(template, name, fetcher);
    setSending(false);
    if (result.ok) {
      setCreated(result.created);
      onCreated?.(result.created.key);
    } else if (result.message) setRefusal(engineRefusal(result.message));
    else setFailed(true);
  };

  const head = <div className="page-sub nf-sub">Opens a pull request in the definition repository that adds the factory.</div>;

  if (created) {
    return (
      <div className="page" data-testid="page-new">
        <TopBar title="New factory" />
        <div className="list-page nf">
          {head}
          <div className="nf-success" data-testid="nf-success">
            <div className="nf-success-head">
              <span className="ficon" style={{ background: created.color }}>{created.letter}</span>
              <span className="nf-success-name" data-testid="nf-success-name">{created.key}</span>
            </div>
            <div className="nf-success-state">
              <span className="nf-dot" />
              Pull request opened
            </div>
            <a className="nf-link" data-testid="nf-pr-link" href={created.url} target="_blank" rel="noopener noreferrer">
              {pullRequestLabel(created.url, created.pullRequest)}
            </a>
            <div className="nf-note">The factory goes live after you merge the pull request and promote.</div>
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className="page" data-testid="page-new">
      <TopBar title="New factory" />
      <div className="list-page nf">
        {head}
        <div className="nf-label">Template</div>
        <div className="tpl-row" role="radiogroup" aria-label="Template">
          {TEMPLATE_NAMES.map((key) => {
            const on = template === key;
            return (
              <button key={key} type="button" className={on ? "tpl on" : "tpl"} data-testid={`template-${key}`} role="radio" aria-checked={on} onClick={() => chooseTemplate(key)}>
                <span className="tpl-head">
                  <span className="tpl-name">{key}</span>
                  <span className="tpl-count">{`${TEMPLATES[key].length} stations`}</span>
                  <span className="tpl-radio">{on && <i />}</span>
                </span>
                <Chain stations={TEMPLATES[key]} />
              </button>
            );
          })}
        </div>
        <label className="nf-label" htmlFor="nf-name">Name</label>
        <input
          className={refusal ? "nf-input bad" : "nf-input"}
          id="nf-name"
          data-testid="nf-name"
          spellCheck={false}
          autoComplete="off"
          value={name}
          onChange={(e) => {
            setEdited(e.target.value);
            setRefusal(null);
          }}
        />
        <div id="nf-msg">
          {refusal && <div className="nf-error" data-testid={`nf-error-${refusal.kind}`}>{refusal.message}</div>}
        </div>
        <div className="nf-preview" data-testid="nf-preview">
          <span className="ficon" style={{ background: icon.color }}>{letter}</span>
          <span className="nf-preview-text">
            Letter <b>{letter}</b>
            {" · colour "}
            <span className="mono">{icon.color}</span>
            {" · key "}
            <span className="mono" data-testid="nf-preview-key">{key === "" ? "?" : key}</span>
            . Change both later in <span className="mono">factory.yaml</span>.
          </span>
        </div>
        {failed && <div className="nf-error" data-testid="nf-failed">The pull request was not opened. Try again.</div>}
        <button type="button" className="nf-submit" data-testid="nf-submit" disabled={sending} onClick={() => void submit()}>
          Open pull request
        </button>
      </div>
    </div>
  );
}
