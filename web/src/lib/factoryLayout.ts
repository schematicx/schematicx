import type { Fetcher } from "../api";
import type { FactoryLayout, LayoutEnd, LineShape } from "../types";

const layoutPath = (key: string) => `/api/factories/${encodeURIComponent(key)}/layout`;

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
  if (!isRecord(v) || !Array.isArray(v.c) || !v.c.every(isPoint)) return null;
  const a0 = endOf(v.a0);
  const a1 = endOf(v.a1);
  return { c: v.c.map(([x, y]) => [x, y] as [number, number]), ...(a0 ? { a0 } : {}), ...(a1 ? { a1 } : {}) };
}

/** Keeps the well-formed entries of a layout answer; anything else is dropped. */
export function layoutFrom(body: unknown): FactoryLayout {
  const layout: FactoryLayout = { pos: {}, lines: {} };
  if (!isRecord(body)) return layout;
  if (isRecord(body.pos)) for (const [name, p] of Object.entries(body.pos)) if (isPoint(p)) layout.pos[name] = [p[0], p[1]];
  if (isRecord(body.lines)) {
    for (const [key, v] of Object.entries(body.lines)) {
      const shape = shapeOf(v);
      if (shape) layout.lines[key] = shape;
    }
  }
  return layout;
}

/**
 * Loads the stored map layout of a factory; nothing stored is an empty layout. A read that fails or is not a 2xx is
 * null, which is not the same as empty: a save made from it would overwrite what the server holds. It never rejects.
 */
export async function fetchFactoryLayout(key: string, fetcher: Fetcher = (path, init) => fetch(path, init)): Promise<FactoryLayout | null> {
  try {
    const response = await fetcher(layoutPath(key));
    if (!response.ok) return null;
    return layoutFrom(await response.json());
  } catch {
    return null;
  }
}


/** Stores the whole layout of a factory in place of what was stored; true when the server took it. It never rejects. */
export async function saveLayout(key: string, layout: FactoryLayout, fetcher: Fetcher = (path, init) => fetch(path, init)): Promise<boolean> {
  try {
    const response = await fetcher(layoutPath(key), {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(layout),
    });
    return response.ok;
  } catch {
    return false;
  }
}

/** Forgets the stored layout of a factory, so its map is computed again; true when the server took it. It never rejects. */
export async function resetFactoryLayout(key: string, fetcher: Fetcher = (path, init) => fetch(path, init)): Promise<boolean> {
  try {
    const response = await fetcher(layoutPath(key), { method: "DELETE" });
    return response.ok;
  } catch {
    return false;
  }
}

/**
 * Forgets the stored shape of the line `edge` (`<from>><to>`), so it is drawn on its computed path; true when the server
 * took it. It never rejects.
 */
export async function deleteLine(key: string, edge: string, fetcher: Fetcher = (path, init) => fetch(path, init)): Promise<boolean> {
  try {
    const response = await fetcher(`${layoutPath(key)}/lines/${encodeURIComponent(edge)}`, { method: "DELETE" });
    return response.ok;
  } catch {
    return false;
  }
}
