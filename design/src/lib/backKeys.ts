/** Esc, ⌘[ or Ctrl+[: the keys that go back from a ticket page or a floor map. */
export function isBackKey(event: KeyboardEvent): boolean {
  if (event.isComposing) return false;
  return event.key === "Escape" || (event.key === "[" && (event.metaKey || event.ctrlKey));
}

/** A field the person types in, where Esc belongs to the field. */
export function isTypingTarget(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false;
  if (target.matches("input, textarea, select")) return true;
  return target.closest('[contenteditable]:not([contenteditable="false"])') !== null;
}

/** An open menu or list box takes Esc to close itself. */
export function isMenuOpen(): boolean {
  return document.querySelector('[role="menu"], [role="listbox"]') !== null;
}
