import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { cleanText } from "../lib/text";

interface Props {
  factoryKey: string;
  /** The entry station the work item starts from. */
  station: { name: string; title: string };
  /** The `OWNER/REPO` list a work item can start in; the picker shows only when there is a choice. */
  repos: readonly string[];
  fetcher?: typeof fetch;
  /** Called with the new work item's id once the engine has stored it. */
  onStarted: (id: string) => void;
  onClose: () => void;
}

const TITLE_MISSING = "Give the work item a title.";
const NOT_STARTED = "The work item was not started. Try again.";

/** Starts a work item at an entry station: `POST /api/factories/{key}/work-items`. */
export function RunDialog({ factoryKey, station, repos, fetcher, onStarted, onClose }: Props) {
  const ids = useId();
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [repo, setRepo] = useState(repos[0] ?? "");
  const [error, setError] = useState<string | null>(null);
  const [sending, setSending] = useState(false);
  const picksRepo = repos.length > 1;
  const titleField = useRef<HTMLInputElement>(null);

  useEffect(() => titleField.current?.focus(), []);

  // Capture on the document, so Escape closes the dialog before the floor's own Escape clears the station.
  useEffect(() => {
    const closeOnEscape = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      event.stopPropagation();
      onClose();
    };
    document.addEventListener("keydown", closeOnEscape, true);
    return () => document.removeEventListener("keydown", closeOnEscape, true);
  }, [onClose]);

  const start = async (event: FormEvent) => {
    event.preventDefault();
    if (sending) return;
    if (title.trim() === "") {
      setError(TITLE_MISSING);
      return;
    }
    setSending(true);
    setError(null);
    const body = { station: station.name, title: title.trim(), description, ...(picksRepo ? { repo } : {}) };
    const request = fetcher ?? fetch;
    try {
      const response = await request(`/api/factories/${encodeURIComponent(factoryKey)}/work-items`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      });
      const answer = (await response.json().catch(() => null)) as { id?: unknown; message?: unknown } | null;
      if (response.ok && typeof answer?.id === "string") {
        onStarted(answer.id);
        return;
      }
      setError(typeof answer?.message === "string" && answer.message !== "" ? answer.message : NOT_STARTED);
    } catch {
      setError(NOT_STARTED);
    }
    setSending(false);
  };

  return (
    <div className="run-scrim">
      <form className="run-dialog" role="dialog" aria-modal="true" aria-labelledby={`${ids}-heading`} data-testid="run-dialog" onSubmit={(e) => void start(e)}>
        <h2 className="run-heading" id={`${ids}-heading`} data-testid="run-heading">
          {`Run from ${cleanText(station.title)}`}
        </h2>
        <label className="nf-label" htmlFor={`${ids}-title`}>
          Title
        </label>
        <input
          id={`${ids}-title`}
          className={error === TITLE_MISSING ? "nf-input run-field bad" : "nf-input run-field"}
          data-testid="run-title"
          aria-required="true"
          ref={titleField}
          value={title}
          onChange={(e) => setTitle(e.target.value)}
        />
        <label className="nf-label run-gap" htmlFor={`${ids}-description`}>
          Description
        </label>
        <textarea
          id={`${ids}-description`}
          className="nf-input run-field run-description"
          data-testid="run-description"
          value={description}
          onChange={(e) => setDescription(e.target.value)}
        />
        {picksRepo && (
          <>
            <label className="nf-label run-gap" htmlFor={`${ids}-repo`}>
              Repository
            </label>
            <select id={`${ids}-repo`} className="nf-input run-field" data-testid="run-repo" value={repo} onChange={(e) => setRepo(e.target.value)}>
              {repos.map((r) => (
                <option key={r} value={r}>
                  {cleanText(r)}
                </option>
              ))}
            </select>
          </>
        )}
        {error !== null && (
          <div className="nf-error" role="alert" data-testid="run-error">
            {error}
          </div>
        )}
        <div className="run-actions">
          <button type="button" className="ov-btn" data-testid="run-cancel" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="nf-submit run-start" data-testid="run-start" disabled={sending}>
            Start
          </button>
        </div>
      </form>
    </div>
  );
}
