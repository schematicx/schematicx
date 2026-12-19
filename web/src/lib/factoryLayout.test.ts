import { describe, expect, it, vi } from "vitest";
import { createApi } from "../api";
import { CORE_LAYOUT } from "../fixtures/oldFloors";
import { deleteLine, fetchFactoryLayout, layoutFrom, resetFactoryLayout, saveLine, saveStationPosition } from "./factoryLayout";

const answer = (body: unknown, status = 200) => vi.fn(() => Promise.resolve(new Response(JSON.stringify(body), { status }))) as unknown as typeof fetch;

describe("saveStationPosition", () => {
  it("Given a position When saved Then a PUT with [x, y] goes to the station's layout path", async () => {
    // Given
    const fetcher = answer({}, 200);

    // When
    const ok = await saveStationPosition("a b", "fix", 640, 372, fetcher);

    // Then
    expect(ok).toBe(true);
    const [url, init] = (fetcher as unknown as ReturnType<typeof vi.fn>).mock.calls[0]!;
    expect(url).toBe("/api/factories/a%20b/layout/pos/fix");
    expect(init.method).toBe("PUT");
    expect(init.body).toBe("[640,372]");
  });

  it("Given a server refusal When saved Then it reports failure", async () => {
    // Given
    const fetcher = answer({ message: "no" }, 500);

    // When
    const ok = await saveStationPosition("core", "fix", 1, 2, fetcher);

    // Then
    expect(ok).toBe(false);
  });

  it("Given a request that throws When saved Then it reports failure without throwing", async () => {
    // Given
    const fetcher = vi.fn(() => Promise.reject(new Error("offline"))) as unknown as typeof fetch;

    // When
    const ok = await saveStationPosition("core", "fix", 1, 2, fetcher);

    // Then
    expect(ok).toBe(false);
  });

  it("Given Go's client When Review of core is moved to 320, 140 Then PUT /api/factories/core/layout/pos/review carries [320, 140]", async () => {
    // Given
    const fetcher = answer({ pos: { review: [320, 140] }, lines: {} }, 200);
    const api = createApi(fetcher);

    // When
    const ok = await api.saveStationPosition("core", "review", 320, 140);

    // Then
    const [url, init] = (fetcher as unknown as ReturnType<typeof vi.fn>).mock.calls[0]!;
    expect([ok, url, init.method, JSON.parse(init.body)]).toEqual([true, "/api/factories/core/layout/pos/review", "PUT", [320, 140]]);
  });

  it("Given Go's client and a server that answers 400 When Review of core is moved Then the save gives false", async () => {
    // Given
    const api = createApi(answer({ error: "a point needs exactly 2 numbers" }, 400));

    // When
    const ok = await api.saveStationPosition("core", "review", 320, 140);

    // Then
    expect(ok).toBe(false);
  });
});

describe("saveLine", () => {
  const line = { c: [[355, 500], [835, 500]] as [number, number][], a0: { side: "b" as const, t: 0.5 }, a1: { side: "r" as const, t: 0.25 } };

  it("Given a shaped line When saved Then a PUT with c, a0 and a1 goes to the URL-encoded edge path", async () => {
    // Given
    const fetcher = answer({}, 200);

    // When
    const ok = await saveLine("a b", "merge>build", line, fetcher);

    // Then
    expect(ok).toBe(true);
    const [url, init] = (fetcher as unknown as ReturnType<typeof vi.fn>).mock.calls[0]!;
    expect(url).toBe("/api/factories/a%20b/layout/lines/merge%3Ebuild");
    expect(init.method).toBe("PUT");
    expect(JSON.parse(init.body)).toEqual(line);
  });

  it("Given a server refusal When a line is saved Then it reports failure", async () => {
    // Given
    const fetcher = answer({ message: "no" }, 400);

    // When
    const ok = await saveLine("core", "merge>build", line, fetcher);

    // Then
    expect(ok).toBe(false);
  });

  it("Given a request that throws When a line is saved Then it reports failure without throwing", async () => {
    // Given
    const fetcher = vi.fn(() => Promise.reject(new Error("offline"))) as unknown as typeof fetch;

    // When
    const ok = await saveLine("core", "merge>build", line, fetcher);

    // Then
    expect(ok).toBe(false);
  });
});

describe("deleteLine", () => {
  it("Given an edge key When deleted Then a DELETE goes to the URL-encoded edge path", async () => {
    // Given
    const fetcher = answer({}, 200);

    // When
    const ok = await deleteLine("a b", "merge>build", fetcher);

    // Then
    expect(ok).toBe(true);
    const [url, init] = (fetcher as unknown as ReturnType<typeof vi.fn>).mock.calls[0]!;
    expect(url).toBe("/api/factories/a%20b/layout/lines/merge%3Ebuild");
    expect(init.method).toBe("DELETE");
  });

  it("Given a server refusal When a line is deleted Then it reports failure", async () => {
    // Given
    const fetcher = answer({ message: "no" }, 500);

    // When
    const ok = await deleteLine("core", "merge>build", fetcher);

    // Then
    expect(ok).toBe(false);
  });

  it("Given a request that throws When a line is deleted Then it reports failure without throwing", async () => {
    // Given
    const fetcher = vi.fn(() => Promise.reject(new Error("offline"))) as unknown as typeof fetch;

    // When
    const ok = await deleteLine("core", "merge>build", fetcher);

    // Then
    expect(ok).toBe(false);
  });
});

describe("resetFactoryLayout", () => {
  it("Given a factory key When reset Then a DELETE goes to the layout path", async () => {
    // Given
    const fetcher = answer({}, 200);

    // When
    const ok = await resetFactoryLayout("a b", fetcher);

    // Then
    expect(ok).toBe(true);
    const [url, init] = (fetcher as unknown as ReturnType<typeof vi.fn>).mock.calls[0]!;
    expect(url).toBe("/api/factories/a%20b/layout");
    expect(init.method).toBe("DELETE");
  });

  it("Given a server refusal When reset Then it reports failure", async () => {
    // Given
    const fetcher = answer({ message: "no" }, 500);

    // When
    const ok = await resetFactoryLayout("core", fetcher);

    // Then
    expect(ok).toBe(false);
  });

  it("Given a request that throws When reset Then it reports failure without throwing", async () => {
    // Given
    const fetcher = vi.fn(() => Promise.reject(new Error("offline"))) as unknown as typeof fetch;

    // When
    const ok = await resetFactoryLayout("core", fetcher);

    // Then
    expect(ok).toBe(false);
  });
});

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

  it("Given nothing is saved When fetched Then there is no layout", async () => {
    // Given
    const fetcher = answer({ pos: {}, lines: {} });

    // When
    const layout = await fetchFactoryLayout("core", fetcher);

    // Then
    expect(layout).toBeNull();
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
    const fetcher = vi.fn(() => Promise.reject(new Error("offline"))) as unknown as typeof fetch;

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
    // Given / When
    const layout = layoutFrom(body);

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

describe("request encoding", () => {
  it("Given a station name with a slash and a space When saved Then the path segment is encoded", async () => {
    // Given
    const fetcher = answer({});

    // When
    await saveStationPosition("core", "a/b c", 1, 2, fetcher);

    // Then
    expect(fetcher).toHaveBeenCalledWith("/api/factories/core/layout/pos/a%2Fb%20c", expect.anything());
  });

  it("Given an edge with a slash in a station name When a line is deleted Then the edge is one encoded segment", async () => {
    // Given
    const fetcher = answer({});

    // When
    await deleteLine("core", "a/b>c d", fetcher);

    // Then
    expect(fetcher).toHaveBeenCalledWith("/api/factories/core/layout/lines/a%2Fb%3Ec%20d", expect.anything());
  });
});

describe("fetchFactoryLayout failures", () => {
  it("Given a body that is not JSON When fetched Then there is no layout", async () => {
    // Given
    const fetcher = vi.fn(() => Promise.resolve(new Response("not json", { status: 200 }))) as unknown as typeof fetch;

    // When
    const layout = await fetchFactoryLayout("core", fetcher);

    // Then
    expect(layout).toBeNull();
  });

  it("Given a layout with only malformed entries When fetched Then there is no layout", async () => {
    // Given
    const fetcher = answer({ pos: { fix: "x" }, lines: { "a>b": { c: "x" } } });

    // When
    const layout = await fetchFactoryLayout("core", fetcher);

    // Then
    expect(layout).toBeNull();
  });
});
