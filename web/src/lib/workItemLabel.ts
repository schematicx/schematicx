/** A work item's floor ref (`C-37`), which every work item has, with or without an issue. */
export function numberLabel(workItem: { ref: string }): string {
  return workItem.ref;
}

/** `<ref> <title>`, as `C-37 Fix the login`. */
export function labelled(workItem: { ref: string; title: string }): string {
  return `${numberLabel(workItem)} ${workItem.title}`;
}

/** The key of a work item in test ids: its floor ref. */
export function testKey(workItem: { ref: string }): string {
  return workItem.ref;
}

const REF = /^[a-z]+-\d+$/i;

/** True when `query` is written as a ref (`c-3`) and the work item's ref starts with it, as `C-3` and `C-30` do. */
export function matchesRef(workItem: { ref: string }, query: string): boolean {
  const needle = query.trim().toLowerCase();
  return REF.test(needle) && workItem.ref.toLowerCase().startsWith(needle);
}

/** The text a search matches a work item by: its ref and, when it has an issue, `#<n>`. */
export function searchKeys(workItem: { ref: string; number?: number | undefined }): string[] {
  return workItem.number === undefined ? [workItem.ref] : [workItem.ref, `#${workItem.number}`];
}
