import { useEffect, useLayoutEffect, useRef, type ReactNode } from "react";

interface FilterOption {
  key: string;
  label: string;
  checked: boolean;
  count?: number | undefined;
  /** A CSS colour drawn as a dot before the label. */
  dot?: string | undefined;
  /**
   * Chooses the option and closes the menu in one change; in a `multi` picker it toggles the option and leaves the menu
   * open. Without it the item is a label that only shows whether it is checked.
   */
  onChoose?: () => void;
}

export interface FilterPicker {
  /** Test id of the button; the menu is `<id>-menu`, each item `<id>-<key>` and its count `<id>-count-<key>`. */
  id: string;
  /** The dim key, such as "Status"; the button is named as it reads, `<label> <value>` and then the value's count. */
  label: string;
  /** The current choice, drawn bright after the label. */
  value: string;
  /** A count drawn dim after the value. */
  valueCount?: number | undefined;
  open: boolean;
  onOpen: (open: boolean) => void;
  options: FilterOption[];
  /** Several options may be checked at once: the items are `menuitemcheckbox` and choosing one keeps the menu open. */
  multi?: boolean;
}

export interface FilterSort {
  /** Test id of the ⇅ button, with the same menu and item ids as a picker. */
  id: string;
  /** The current sort's label; the button is named `Sort: <label>`, or `<label>: <text>` when `text` is given. */
  label: string;
  /** A visible value, drawn with a ▾ caret in place of the ⇅ icon. */
  text?: string;
  open: boolean;
  onOpen: (open: boolean) => void;
  options: FilterOption[];
  /** Drawn in the menu to the right of the options, which then stand in a column of their own, such as a calendar. */
  side?: ReactNode;
}

interface Search {
  searchId: string;
  query: string;
  onQuery: (query: string) => void;
  placeholder: string;
}

type Props = {
  pickers: FilterPicker[];
  /** The ⇅ menu; without it the row has no sort button. */
  sort?: FilterSort;
  /** Drawn at the right end of the row, before the sort button, such as a segmented switch. */
  controls?: ReactNode;
  className?: string;
} & (Search | { searchId?: undefined });

function SearchGlyph() {
  return (
    <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" aria-hidden="true">
      <circle cx="7" cy="7" r="4.5" />
      <path d="M10.5 10.5L14 14" />
    </svg>
  );
}

function typingElementFocused(): boolean {
  const el = document.activeElement;
  if (!(el instanceof HTMLElement)) return false;
  return el.tagName === "INPUT" || el.tagName === "TEXTAREA" || el.isContentEditable || el.getAttribute("contenteditable") === "true";
}

interface MenuProps {
  id: string;
  open: boolean;
  onOpen: (open: boolean) => void;
  options: FilterOption[];
  buttonClass: string;
  ariaLabel?: string;
  right?: boolean;
  multi?: boolean | undefined;
  side?: ReactNode;
  children: ReactNode;
}

const MENU_GUTTER = 8;

// A menu hangs from its button, so near the window's edge it would widen the scrolling page; it is moved back inside.
function keepInsidePage(menu: HTMLElement) {
  menu.style.transform = "";
  const page = menu.closest(".page") ?? document.documentElement;
  const bounds = page.getBoundingClientRect();
  const left = bounds.left + page.clientLeft + MENU_GUTTER;
  const right = bounds.left + page.clientLeft + page.clientWidth - MENU_GUTTER;
  const box = menu.getBoundingClientRect();
  const shift = box.right > right ? Math.max(right - box.right, left - box.left) : Math.max(0, left - box.left);
  if (shift !== 0) menu.style.transform = `translateX(${shift}px)`;
}

function Menu({ id, open, onOpen, options, buttonClass, ariaLabel, right = false, multi = false, side, children }: MenuProps) {
  const root = useRef<HTMLDivElement>(null);
  const menu = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    const el = menu.current;
    if (!open || el === null) return;
    keepInsidePage(el);
    const onResize = () => keepInsidePage(el);
    window.addEventListener("resize", onResize);
    if (typeof ResizeObserver === "undefined") return () => window.removeEventListener("resize", onResize);
    // A transform leaves the observed boxes alone, so moving the menu does not call the observer again.
    const observer = new ResizeObserver(onResize);
    observer.observe(el);
    observer.observe(el.closest(".page") ?? document.documentElement);
    return () => {
      window.removeEventListener("resize", onResize);
      observer.disconnect();
    };
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const away = (event: MouseEvent) => {
      if (!(event.target instanceof Node && root.current?.contains(event.target))) onOpen(false);
    };
    // On the document, so Escape also closes a menu opened from the URL with focus on the body or in the search field.
    const escape = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      onOpen(false);
    };
    document.addEventListener("mousedown", away);
    document.addEventListener("keydown", escape);
    return () => {
      document.removeEventListener("mousedown", away);
      document.removeEventListener("keydown", escape);
    };
  }, [open, onOpen]);

  const items = options.map(({ key, label, checked, count, dot, onChoose }) => {
    const parts = (
      <>
        {multi && (
          <span className={checked ? "fr-box on" : "fr-box"} aria-hidden="true">
            {checked ? "✓" : ""}
          </span>
        )}
        {dot !== undefined && <span className="fr-dot" aria-hidden="true" style={{ backgroundColor: dot }} />}
        <span className="fr-name" data-testid={`${id}-label-${key}`}>{label}</span>
        {count !== undefined && (
          <span className="fr-n" data-testid={`${id}-count-${key}`}>
            {count}
          </span>
        )}
        {!multi && (
          <span className="fr-ck" aria-hidden="true">
            {checked ? "✓" : ""}
          </span>
        )}
      </>
    );
    const role = multi ? "menuitemcheckbox" : "menuitemradio";
    return onChoose === undefined ? (
      <div key={key} role={role} aria-checked={checked} aria-disabled="true" className="fr-item fr-label" data-testid={`${id}-${key}`}>
        {parts}
      </div>
    ) : (
      <button key={key} type="button" role={role} aria-checked={checked} className="fr-item" data-testid={`${id}-${key}`} onClick={onChoose}>
        {parts}
      </button>
    );
  });

  return (
    <div
      role="presentation"
      className={right ? "fr-wrap fr-end" : "fr-wrap"}
      ref={root}
      onKeyDown={(event) => {
        if (event.key !== "Escape" || !open) return;
        event.stopPropagation();
        onOpen(false);
      }}
      // A null relatedTarget (window blur, Safari's unfocusable buttons on click) is left to the outside mousedown.
      onBlur={(event) => {
        const next = event.relatedTarget as Node | null;
        if (open && next && !root.current?.contains(next)) onOpen(false);
      }}
    >
      <button
        type="button"
        className={open ? `${buttonClass} open` : buttonClass}
        aria-haspopup={side !== undefined ? "dialog" : "menu"}
        aria-expanded={open}
        aria-label={ariaLabel}
        data-testid={id}
        onClick={() => onOpen(!open)}
      >
        {children}
      </button>
      {open && side === undefined && (
        <div ref={menu} className={right ? "fr-menu right" : "fr-menu"} role="menu" data-testid={`${id}-menu`}>
          {items}
        </div>
      )}
      {/* A menu may hold only menu items, so the choices are the menu and the side (a calendar's buttons) sits beside it. */}
      {open && side !== undefined && (
        <div ref={menu} className={right ? "fr-menu right fr-split" : "fr-menu fr-split"} role="dialog" aria-label={ariaLabel} data-testid={`${id}-menu`}>
          <div className="fr-opts" role="menu" aria-label={ariaLabel}>
            {items}
          </div>
          {side}
        </div>
      )}
    </div>
  );
}

/** One picker's `<label> <value> ▾` button and its menu, as the filter row draws them, for use outside the row. */
export function PickerMenu({ picker }: { picker: FilterPicker }) {
  return (
    <Menu
      id={picker.id}
      open={picker.open}
      onOpen={picker.onOpen}
      options={picker.options}
      multi={picker.multi}
      buttonClass="fr-pick"
      ariaLabel={[picker.label, picker.value, picker.valueCount].filter((part) => part !== undefined).join(" ")}
    >
      {/* The spaces between the flex items are not drawn; they keep the words apart in the text axe reads. */}
      <span className="fr-l">{picker.label}</span>{" "}
      <span className="fr-v">
        {picker.value}
        {picker.valueCount !== undefined && (
          <>
            {" "}
            <span className="fr-vn">{picker.valueCount}</span>
          </>
        )}
      </span>
      <span className="fr-caret" aria-hidden="true">▾</span>
    </Menu>
  );
}

/** One row of list filters: an optional search field ("/" focuses it), single- or multi-choice picker menus and an optional ⇅ sort menu at the end. */
export function FilterRow(props: Props) {
  const { pickers, sort, controls, className } = props;
  return (
    <div className={className ? `filter-row ${className}` : "filter-row"} data-testid="filter-row">
      {props.searchId !== undefined && <SearchField {...props} />}
      {pickers.map((picker) => (
        <PickerMenu key={picker.id} picker={picker} />
      ))}
      {controls !== undefined && <div className="fr-controls">{controls}</div>}
      {sort && sort.text === undefined && (
        <Menu id={sort.id} open={sort.open} onOpen={sort.onOpen} options={sort.options} side={sort.side} buttonClass="fr-sort" ariaLabel={`Sort: ${sort.label}`} right>
          <span aria-hidden="true">⇅</span>
        </Menu>
      )}
      {sort && sort.text !== undefined && (
        <Menu id={sort.id} open={sort.open} onOpen={sort.onOpen} options={sort.options} side={sort.side} buttonClass="fr-pick" ariaLabel={`${sort.label}: ${sort.text}`} right>
          <span className="fr-v">{sort.text}</span>
          <span className="fr-caret" aria-hidden="true">▾</span>
        </Menu>
      )}
    </div>
  );
}

function SearchField({ searchId, query, onQuery, placeholder }: Search) {
  const input = useRef<HTMLInputElement>(null);

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "/" || event.ctrlKey || event.metaKey || event.altKey || typingElementFocused()) return;
      event.preventDefault();
      input.current?.focus();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);

  return (
    <label className="is-search fr-search">
      <SearchGlyph />
      <input
        ref={input}
        type="text"
        className="is-search-input"
        placeholder={placeholder}
        aria-label={placeholder}
        value={query}
        data-testid={searchId}
        onChange={(event) => onQuery(event.target.value)}
      />
      <span className="is-search-hint" aria-hidden="true">/</span>
    </label>
  );
}
