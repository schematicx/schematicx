import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { useAppearance } from "../lib/useAppearance";
import type { Appearance } from "../lib/theme";

const APPEARANCES: { value: Appearance; label: string }[] = [
  { value: "light", label: "Light" },
  { value: "dark", label: "Dark" },
  { value: "system", label: "System" },
];

const ACCOUNT_NAME = "Account";

export function AccountMenu() {
  const [open, setOpen] = useState(false);
  const [appearance, setAppearance] = useAppearance();
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (!open) return;
    const away = (event: MouseEvent) => {
      if (!(event.target instanceof Node && root.current?.contains(event.target))) setOpen(false);
    };
    document.addEventListener("mousedown", away);
    return () => document.removeEventListener("mousedown", away);
  }, [open]);

  const menu = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (open) menu.current?.querySelector<HTMLElement>('[role^="menuitem"]')?.focus();
  }, [open]);

  const arrow = (event: React.KeyboardEvent) => {
    if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
    const items = [...(menu.current?.querySelectorAll<HTMLElement>('[role^="menuitem"]') ?? [])];
    if (items.length === 0) return;
    event.preventDefault();
    const at = items.findIndex((item) => item === document.activeElement);
    items[(at + (event.key === "ArrowDown" ? 1 : -1) + items.length) % items.length]?.focus();
  };

  // A null relatedTarget (window blur, Safari's unfocusable buttons on click) is left to the mousedown handler.
  const leave = (event: React.FocusEvent) => {
    const next = event.relatedTarget as Node | null;
    if (open && next && !root.current?.contains(next)) setOpen(false);
  };

  const choose = (value: Appearance) => () => {
    setOpen(false);
    trigger.current?.focus();
    setAppearance(value);
  };

  const closeOnEscape = (e: KeyboardEvent) => {
    if (e.key !== "Escape" || !open) return;
    e.stopPropagation();
    setOpen(false);
    trigger.current?.focus();
  };

  return (
    <div className="account" role="presentation" ref={root} onBlur={leave} onKeyDown={closeOnEscape}>
      <div className="account-row">
        <span className="avatar" data-testid="account-avatar" aria-hidden="true">
          {ACCOUNT_NAME.charAt(0)}
        </span>
        <div className="account-text">
          <span className="account-name">{ACCOUNT_NAME}</span>
        </div>
        <button ref={trigger} type="button" className="account-button" aria-label="Account menu" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)}>
          ⋯
        </button>
      </div>
      {open && (
        <div className="account-menu" role="menu" tabIndex={-1} ref={menu} onKeyDown={arrow}>
          <div className="account-label">APPEARANCE</div>
          {APPEARANCES.map(({ value, label }) => (
            <button key={value} type="button" role="menuitemradio" aria-checked={appearance === value} className="account-item" onClick={choose(value)}>
              {label}
              {appearance === value && <span className="account-check">✓</span>}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
