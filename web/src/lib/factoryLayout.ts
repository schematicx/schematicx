import type { Fetcher } from "../api";
import type { FactoryLayout, LayoutEnd, LineShape } from "../types";

const browserFetch: Fetcher = (path, init) => fetch(path, init);

const isRecord = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
const isPoint = (v: unknown): v is [number, number] =>
  Array.isArray(v) && v.length === 2 && v.every((n) => typeof n === "number" && Number.isFinite(n));

function endOf(v: unknown): LayoutEnd | undefined {
  if (!isRecord(v)) return undefined;
  const { side, t } = v;
  if ((side === "l" || side === "r" || side === "t" || side === "b") && typeof t === "number" && t >= 0 && t <= 1) return { side, t };
  return undefined;
}

function shapeOf(v: unknown): LineShape | null {
  if (!isRecord(v) || !Array.isArray(v['c']) || !v['c'].every(isPoint)) return null;
  const a0 = endOf(v['a0']);
  const a1 = endOf(v['a1']);
  return { c: v['c'].map(([x, y]) => [x, y] as [number, number]), ...(a0 ? { a0 } : {}), ...(a1 ? { a1 } : {}) };
}

/** Keeps the well-formed entries of a layout answer; anything else is dropped. */
export function layoutFrom(body: unknown): FactoryLayout {
  const layout: FactoryLayout = { pos: {}, lines: {} };
  if (!isRecord(body)) return layout;
  if (isRecord(body['pos'])) for (const [name, p] of Object.entries(body['pos'])) if (isPoint(p)) layout.pos[name] = [p[0], p[1]];
  if (isRecord(body['lines'])) {
    for (const [key, v] of Object.entries(body['lines'])) {
      const shape = shapeOf(v);
      if (shape) layout.lines[key] = shape;
    }
  }
  return layout;
}

/** Saves one station's position; true when the server accepted it. It never rejects. */
export async function saveStationPosition(key: string, station: string, x: number, y: number, fetcher: Fetcher = browserFetch): Promise<boolean> {
  try {
    const response = await fetcher(`/api/factories/${encodeURIComponent(key)}/layout/pos/${encodeURIComponent(station)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify([x, y]),
    });
    return response.ok;
  } catch {
    return false;
  }
}

/** Saves one line's shape under its `from>to` key; true when the server accepted it. It never rejects. */
export async function saveLine(
  key: string,
  edge: string,
  line: LineShape,
  fetcher: Fetcher = browserFetch,
): Promise<boolean> {
  try {
    const response = await fetcher(`/api/factories/${encodeURIComponent(key)}/layout/lines/${encodeURIComponent(edge)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ c: line.c, a0: line.a0, a1: line.a1 }),
    });
    return response.ok;
  } catch {
    return false;
  }
}

/** Removes one line's saved shape so it is drawn automatically again; true when the server accepted it. It never rejects. */
export async function deleteLine(key: string, edge: string, fetcher: Fetcher = browserFetch): Promise<boolean> {
  try {
    const response = await fetcher(`/api/factories/${encodeURIComponent(key)}/layout/lines/${encodeURIComponent(edge)}`, {
      method: "DELETE",
    });
    return response.ok;
  } catch {
    return false;
  }
}

/** Clears the saved layout of a factory; true when the server accepted it. It never rejects. */
export async function resetFactoryLayout(key: string, fetcher: Fetcher = browserFetch): Promise<boolean> {
  try {
    const response = await fetcher(`/api/factories/${encodeURIComponent(key)}/layout`, { method: "DELETE" });
    return response.ok;
  } catch {
    return false;
  }
}

/** Loads the saved map layout of a factory. A missing, empty or failed layout is no layout (null); it never rejects. */
export async function fetchFactoryLayout(key: string, fetcher: Fetcher = browserFetch): Promise<FactoryLayout | null> {
  try {
    const response = await fetcher(`/api/factories/${encodeURIComponent(key)}/layout`);
    if (!response.ok) return null;
    const layout = layoutFrom(await response.json());
    return Object.keys(layout.pos).length + Object.keys(layout.lines).length > 0 ? layout : null;
  } catch {
    return null;
  }
}
