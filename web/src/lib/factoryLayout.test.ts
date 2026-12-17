import { describe, expect, it, vi } from "vitest";
import type { Fetcher } from "../api";
import type { FactoryLayout } from "../types";
import { deleteLine, fetchFactoryLayout, layoutFrom, resetFactoryLayout, saveLayout } from "./factoryLayout";

const answer = (body: unknown, status = 200) => vi.fn<Fetcher>(() => Promise.resolve(new Response(JSON.stringify(body), { status })));

const CORE_LAYOUT: FactoryLayout = {
  pos: { fix: [640, 372] },
  lines: { "merge>build": { a0: { side: "b", t: 0.5 }, a1: { side: "b", t: 0.5 }, c: [[355, 470], [835, 470]] } },
};

describe("fetchFactoryLayout", () => {
  it("Given a saved layout When fetched Then it returns the positions and line shapes", async () => {
    // Given
    const fetcher = answer(CORE_LAYOUT);

    // When
    const layout = await fetchFactoryLayout("core", fetcher);

    // Then
    expect(layout).toEqual(CORE_LAYOUT);
  });

  it("Given a key needing encoding When fetched Then the layout of that factory is requested", async () => {
    // Given
    const fetcher = answer(CORE_LAYOUT);

    // When
    await fetchFactoryLayout("a b", fetcher);

    // Then
    expect(fetcher).toHaveBeenCalledWith("/api/factories/a%20b/layout");
  });

  it("Given nothing is saved When fetched Then the layout is empty", async () => {
    // Given
    const fetcher = answer({ pos: {}, lines: {} });

    // When
    const layout = await fetchFactoryLayout("core", fetcher);

    // Then
    expect(layout).toEqual({ pos: {}, lines: {} });
  });

  it("Given a 404 When fetched Then there is no layout", async () => {
    // Given
    const fetcher = answer({ message: "unknown" }, 404);

    // When
    const layout = await fetchFactoryLayout("core", fetcher);

    // Then
    expect(layout).toBeNull();
  });

  it("Given a request that fails When fetched Then there is no layout and nothing is thrown", async () => {
    // Given
    const fetcher = vi.fn<Fetcher>(() => Promise.reject(new Error("offline")));

    // When
    const layout = await fetchFactoryLayout("core", fetcher);

    // Then
    expect(layout).toBeNull();
  });

  it("Given an answer with a malformed point and a good one When fetched Then only the good one is kept", async () => {
    // Given
    const fetcher = answer({ pos: { fix: [1, 2], build: [1], plan: ["a", 2] }, lines: { "a>b": { c: [[1]] } } });

    // When
    const layout = await fetchFactoryLayout("core", fetcher);

    // Then
    expect(layout).toEqual({ pos: { fix: [1, 2] }, lines: {} });
  });
});

const lineWith = (extra: Record<string, unknown>) => ({ c: [[1, 2], [3, 4]], ...extra });

describe("layoutFrom line ends", () => {
  it.each([
    ["l", 0],
    ["r", 1],
    ["t", 0.5],
    ["b", 0.25],
  ])("Given an end on side %s at t %s When read Then the anchor is kept", (side, t) => {
    // Given
    const body = { lines: { "a>b": lineWith({ a0: { side, t } }) } };

    // When
    const layout = layoutFrom(body);

    // Then
    expect(layout.lines["a>b"]).toEqual({ c: [[1, 2], [3, 4]], a0: { side, t } });
  });

  it.each([
    ["an unknown side", { side: "x", t: 0.5 }],
    ["t below 0", { side: "l", t: -0.1 }],
    ["t above 1", { side: "l", t: 1.1 }],
    ["a string t", { side: "l", t: "0.5" }],
    ["a missing t", { side: "l" }],
    ["a non-object", "l"],
  ])("Given an end with %s When read Then only that anchor is dropped", (_name, bad) => {
    // Given
    const good = { side: "r", t: 0.75 };
    const body = { lines: { "a>b": lineWith({ a0: bad, a1: good }) } };

    // When
    const layout = layoutFrom(body);

    // Then
    expect(layout.lines["a>b"]).toEqual({ c: [[1, 2], [3, 4]], a1: good });
  });
});

describe("layoutFrom lines", () => {
  it.each([
    ["a missing c", {}],
    ["a c that is not an array", { c: "x" }],
    ["a point of the wrong length", { c: [[1, 2, 3]] }],
    ["a NaN point", { c: [[Number.NaN, 2]] }],
    ["an Infinity point", { c: [[1, Number.POSITIVE_INFINITY]] }],
    ["string coordinates", { c: [["1", "2"]] }],
    ["a non-object line", 5],
  ])("Given a line with %s next to a valid one When read Then only the valid one survives", (_name, bad) => {
    // Given
    const body = { lines: { "bad>x": bad, "a>b": lineWith({}) } };

    // When
    const layout = layoutFrom(body);

    // Then
    expect(Object.keys(layout.lines)).toEqual(["a>b"]);
  });

  it("Given a line with no bend points When read Then it is kept", () => {
    // Given
    const body = { lines: { "a>b": { c: [] } } };

    // When
    const layout = layoutFrom(body);

    // Then
    expect(layout.lines["a>b"]).toEqual({ c: [] });
  });
});

describe("layoutFrom input shapes", () => {
  it.each([
    ["null", null],
    ["a string", "x"],
    ["an array", [1, 2]],
    ["pos and lines that are not objects", { pos: [[1, 2]], lines: "x" }],
  ])("Given %s as the body When read Then the layout is empty", (_name, body) => {
    // Given the body from the table
    const input = body;

    // When it is read
    const layout = layoutFrom(input);

    // Then
    expect(layout).toEqual({ pos: {}, lines: {} });
  });

  it("Given a bad station position among good ones When read Then the good ones are kept", () => {
    // Given
    const body = { pos: { fix: [1, 2], build: [1], plan: ["a", 2], ship: [3, 4] } };

    // When
    const layout = layoutFrom(body);

    // Then
    expect(layout.pos).toEqual({ fix: [1, 2], ship: [3, 4] });
  });
});

describe("fetchFactoryLayout failures", () => {
  it("Given a body that is not JSON When fetched Then there is no layout", async () => {
    // Given
    const fetcher = vi.fn<Fetcher>(() => Promise.resolve(new Response("not json", { status: 200 })));

    // When
    const layout = await fetchFactoryLayout("core", fetcher);

    // Then
    expect(layout).toBeNull();
  });

  it("Given a layout with only malformed entries When fetched Then the layout is empty", async () => {
    // Given
    const fetcher = answer({ pos: { fix: "x" }, lines: { "a>b": { c: "x" } } });

    // When
    const layout = await fetchFactoryLayout("core", fetcher);

    // Then
    expect(layout).toEqual({ pos: {}, lines: {} });
  });
});

describe("saveLayout", () => {
  it("Given a layout When saved Then the whole document is PUT to the factory's layout path", async () => {
    // Given
    const fetcher = answer(CORE_LAYOUT);

    // When
    const ok = await saveLayout("a b", CORE_LAYOUT, fetcher);

    // Then
    expect(ok).toBe(true);
    const [path, init] = fetcher.mock.calls[0]!;
    expect([path, init?.method, JSON.parse(String(init?.body))]).toEqual(["/api/factories/a%20b/layout", "PUT", CORE_LAYOUT]);
  });

  it("Given a server refusal When saved Then it reports failure", async () => {
    // Given
    const fetcher = answer({ error: "bad point" }, 400);

    // When
    const ok = await saveLayout("core", CORE_LAYOUT, fetcher);

    // Then
    expect(ok).toBe(false);
  });

  it("Given a request that throws When saved Then it reports failure without throwing", async () => {
    // Given
    const fetcher = vi.fn<Fetcher>(() => Promise.reject(new Error("offline")));

    // When
    const ok = await saveLayout("core", CORE_LAYOUT, fetcher);

    // Then
    expect(ok).toBe(false);
  });
});

describe("resetFactoryLayout", () => {
  it("Given a factory key When reset Then a DELETE goes to the layout path", async () => {
    // Given
    const fetcher = vi.fn<Fetcher>(() => Promise.resolve(new Response(null, { status: 204 })));

    // When
    const ok = await resetFactoryLayout("core", fetcher);

    // Then
    expect(ok).toBe(true);
    expect(fetcher).toHaveBeenCalledWith("/api/factories/core/layout", { method: "DELETE" });
  });

  it("Given a server refusal When reset Then it reports failure", async () => {
    // Given
    const fetcher = answer({ error: "disk full" }, 500);

    // When
    const ok = await resetFactoryLayout("core", fetcher);

    // Then
    expect(ok).toBe(false);
  });

  it("Given a request that throws When reset Then it reports failure without throwing", async () => {
    // Given
    const fetcher = vi.fn<Fetcher>(() => Promise.reject(new Error("offline")));

    // When
    const ok = await resetFactoryLayout("core", fetcher);

    // Then
    expect(ok).toBe(false);
  });
});

describe("deleteLine", () => {
  it("Given a line from merge to build When it is deleted Then a DELETE goes to the line's encoded edge", async () => {
    // Given
    const fetcher = vi.fn<Fetcher>(() => Promise.resolve(new Response(null, { status: 204 })));

    // When
    const ok = await deleteLine("core", "merge>build", fetcher);

    // Then
    expect(ok).toBe(true);
    expect(fetcher).toHaveBeenCalledWith("/api/factories/core/layout/lines/merge%3Ebuild", { method: "DELETE" });
  });

  it("Given a server refusal When a line is deleted Then it reports failure", async () => {
    // Given
    const fetcher = answer({ error: "disk full" }, 500);

    // When
    const ok = await deleteLine("core", "merge>build", fetcher);

    // Then
    expect(ok).toBe(false);
  });
});
